/**
 * The formatted message editor. Loaded
 * lazily with compose, so TipTap stays out of the main bundle. The schema is the safety
 * boundary: paste and drafts are parsed into paragraphs, line breaks, bold, italic,
 * underline, lists, quotes, http/https/mailto links and `data:` PNG/JPEG/GIF pictures, and
 * nothing else survives. The
 * toolbar is portalled into the compose footer (`toolbarHost`) so it stays put while the
 * message scrolls.
 */
import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { EditorContent, Extension, Node, useEditor, useEditorState, type Editor } from '@tiptap/react'
import type { Node as ProseMirrorNode } from '@tiptap/pm/model'
import { Plugin, PluginKey } from '@tiptap/pm/state'
import { Decoration, DecorationSet } from '@tiptap/pm/view'
import StarterKit from '@tiptap/starter-kit'
import {
  BoldIcon,
  ImageIcon,
  ItalicIcon,
  LinkIcon,
  ListIcon,
  ListOrderedIcon,
  MoreHorizontalIcon,
  QuoteIcon,
  RemoveFormattingIcon,
  UnderlineIcon,
} from 'lucide-react'
import { Button } from '@eigenpost/ui/components/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@eigenpost/ui/components/dropdown-menu'
import { Toggle } from '@eigenpost/ui/components/toggle'
import { Tooltip, TooltipContent, TooltipTrigger } from '@eigenpost/ui/components/tooltip'
import { isAllowedLink } from '@/lib/compose-link'
import { SIGNATURE_CLASS } from '@/lib/html-to-text'
import { useT } from '@/i18n'
import { cn } from '@eigenpost/ui/lib/utils'
import { LinkDialog } from './link-dialog'
import { QuotedOriginalNode } from './quoted-original'

/** The account's signature as one block: editable like any text, and
 * written as `div.imapio-signature` so the plain-text part puts `-- ` above it. */
const SignatureNode = Node.create({
  name: 'signature',
  group: 'block',
  content: 'block+',
  defining: true,
  parseHTML() {
    return [{ tag: `div.${SIGNATURE_CLASS}` }]
  },
  renderHTML() {
    return ['div', { class: SIGNATURE_CLASS }, 0]
  },
})

/** `dir="auto"` on each paragraph, and on each list as a whole so its bullets sit on the side
 * its first item reads from. */
function directionDecorations(doc: ProseMirrorNode): DecorationSet {
  const decorations: Decoration[] = []
  doc.descendants((node, pos) => {
    const isList = node.type.name === 'bulletList' || node.type.name === 'orderedList'
    if (!isList && !node.isTextblock) return true
    decorations.push(Decoration.node(pos, pos + node.nodeSize, { dir: 'auto' }))
    return false
  })
  return DecorationSet.create(doc, decorations)
}

/** Each paragraph is written in the direction of its own first letter, whatever the
 * interface's: an Arabic line reads right to left in an English Eigenpost. Only the editor shows
 * it; the HTML sent and saved is unchanged. Tiptap's own text direction option would write
 * `dir` into every element of the sent mail. */
const AutoDirection = Extension.create({
  name: 'autoDirection',
  addProseMirrorPlugins() {
    const key = new PluginKey<DecorationSet>('autoDirection')
    return [
      new Plugin<DecorationSet>({
        key,
        state: {
          init: (_config, state) => directionDecorations(state.doc),
          apply: (tr, previous) => (tr.docChanged ? directionDecorations(tr.doc) : previous),
        },
        props: {
          decorations: (state) => key.getState(state),
        },
      }),
    ]
  },
})

/** The pictures the schema keeps: embedded PNG, JPEG or GIF, never a remote address. */
const PICTURE_SRC = /^data:image\/(?:png|jpeg|gif);base64,[A-Za-z0-9+/=\s]+$/

/** The widest a picture starts, in CSS pixels; a larger one is scaled down. */
const PICTURE_MAX_WIDTH = 320

/** A picture over this many bytes is refused. */
const PICTURE_MAX_BYTES = 200 * 1024

/** An embedded picture (signature logos). `cid` is the Content-ID a reopened
 * draft sent it under, kept so the next save reuses that part. */
const ImageNode = Node.create({
  name: 'image',
  group: 'inline',
  inline: true,
  atom: true,
  draggable: true,
  addAttributes() {
    return {
      src: { default: null },
      alt: { default: '' },
      width: {
        default: null,
        parseHTML: (element) => {
          const width = Number.parseInt(element.getAttribute('width') ?? '', 10)
          return width > 0 && width <= 2000 ? width : null
        },
      },
      cid: {
        default: null,
        parseHTML: (element) => element.getAttribute('data-cid'),
        renderHTML: (attributes) => (attributes.cid ? { 'data-cid': attributes.cid } : {}),
      },
    }
  },
  parseHTML() {
    return [{ tag: 'img[src]', getAttrs: (element) => (PICTURE_SRC.test(element.getAttribute('src') ?? '') ? null : false) }]
  },
  renderHTML({ HTMLAttributes }) {
    return ['img', HTMLAttributes]
  },
})

/** `file` as a `data:` URL. */
function readDataUrl(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result))
    reader.onerror = () => reject(reader.error ?? new Error('picture not read'))
    reader.readAsDataURL(file)
  })
}

/** The picture's natural width, or null when it doesn't decode. */
function naturalWidth(src: string): Promise<number | null> {
  return new Promise((resolve) => {
    const image = new Image()
    image.onload = () => resolve(image.naturalWidth || null)
    image.onerror = () => resolve(null)
    image.src = src
  })
}

export interface RichEditorProps {
  /** The editor's accessible name; "Message" by default. */
  label?: string
  /** The starting document (HTML); read once. */
  initialHtml: string
  /** Called with the document's HTML after every change. */
  onChange: (html: string) => void
  /** Puts the cursor at the start once mounted. */
  autoFocus?: boolean
  editable: boolean
  /** Where the toolbar renders (the compose footer); none until it exists. */
  toolbarHost: HTMLElement | null
  /** Called with the editor once it exists, so compose can focus it. */
  onReady?: (editor: Editor) => void
  /** Called when the editor loses focus. */
  onBlur?: () => void
  /** The editing area's minimum height; compose's by default. */
  minHeight?: 'compose' | 'small'
  /** Offers a Picture button (the signature editor); errors go to `onPictureError`. */
  pictures?: { onError: (message: string) => void }
}

const IS_MAC = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform)

export default function RichEditor({
  label,
  initialHtml,
  onChange,
  autoFocus,
  editable,
  toolbarHost,
  onReady,
  onBlur,
  minHeight = 'compose',
  pictures,
}: RichEditorProps) {
  const t = useT()
  const [linkOpen, setLinkOpen] = useState(false)
  const pictureInput = useRef<HTMLInputElement>(null)
  const editor = useEditor({
    extensions: [
      StarterKit.configure({
        code: false,
        codeBlock: false,
        heading: false,
        horizontalRule: false,
        strike: false,
        trailingNode: false,
        link: {
          openOnClick: false,
          autolink: true,
          linkOnPaste: true,
          defaultProtocol: 'https',
          isAllowedUri: (url) => isAllowedLink(url),
          HTMLAttributes: { rel: 'noopener noreferrer', target: '_blank' },
        },
      }),
      QuotedOriginalNode,
      SignatureNode,
      ImageNode,
      AutoDirection,
    ],
    content: initialHtml,
    editable,
    autofocus: autoFocus ? 'start' : false,
    editorProps: {
      attributes: {
        role: 'textbox',
        'aria-multiline': 'true',
        'aria-label': label ?? t('compose.message'),
        class:
          `${minHeight === 'small' ? 'min-h-16' : 'min-h-48'} text-sm leading-relaxed outline-none [&_p]:my-3 [&_p:first-child]:mt-0 [&_ul]:my-3 [&_ul]:list-disc [&_ul]:ps-6 [&_ol]:my-3 [&_ol]:list-decimal [&_ol]:ps-6 [&_li_p]:my-0 [&_blockquote]:my-3 [&_blockquote]:border-s-2 [&_blockquote]:ps-3 [&_blockquote]:text-muted-foreground [&_a]:text-brand-text [&_a]:underline [&_img]:inline-block [&_img]:max-w-full [&_img.ProseMirror-selectednode]:outline-2 [&_img.ProseMirror-selectednode]:outline-ring`,
      },
      handleKeyDown: (_view, event) => {
        if ((event.ctrlKey || event.metaKey) && !event.shiftKey && !event.altKey && event.key.toLowerCase() === 'k') {
          event.preventDefault()
          setLinkOpen(true)
          return true
        }
        return false
      },
    },
    onUpdate: ({ editor }) => onChange(editor.getHTML()),
    onBlur: () => onBlur?.(),
  })

  // Each instance, not only the first: StrictMode creates and destroys one before the
  // editor that stays.
  useEffect(() => {
    if (editor) onReady?.(editor)
  }, [editor, onReady])

  if (editor && editor.isEditable !== editable) editor.setEditable(editable, false)

  const linkHref = editor?.getAttributes('link').href ?? ''

  async function insertPicture(file: File) {
    if (!editor || !pictures) return
    if (!['image/png', 'image/jpeg', 'image/gif'].includes(file.type)) {
      pictures.onError(t('compose.picture.wrongType'))
      return
    }
    if (file.size > PICTURE_MAX_BYTES) {
      pictures.onError(t('compose.picture.tooLarge'))
      return
    }
    const src = await readDataUrl(file)
    const width = await naturalWidth(src)
    if (width === null) {
      pictures.onError(t('compose.picture.wrongType'))
      return
    }
    editor
      .chain()
      .focus()
      .insertContent({ type: 'image', attrs: { src, width: Math.min(width, PICTURE_MAX_WIDTH) } })
      .run()
  }
  const hasSelection = editor ? !editor.state.selection.empty : false

  return (
    <>
      <EditorContent editor={editor} className="h-full" />
      {editor &&
        toolbarHost &&
        createPortal(
          <Toolbar
            editor={editor}
            onLink={() => setLinkOpen(true)}
            onPicture={pictures ? () => pictureInput.current?.click() : undefined}
          />,
          toolbarHost,
        )}
      {pictures && (
        <input
          ref={pictureInput}
          type="file"
          accept="image/png,image/jpeg,image/gif"
          className="hidden"
          aria-label={t('compose.format.picture')}
          onChange={(event) => {
            const file = event.target.files?.[0]
            event.target.value = ''
            if (file) {
              insertPicture(file).catch((err: unknown) => {
                console.warn('picture not inserted', err)
                pictures.onError(t('compose.picture.wrongType'))
              })
            }
          }}
        />
      )}
      {editor && (
        <LinkDialog
          open={linkOpen}
          onOpenChange={setLinkOpen}
          returnFocus={() => editor.view.dom}
          initialHref={typeof linkHref === 'string' ? linkHref : ''}
          hasSelection={hasSelection}
          onApply={(href, text) => {
            setLinkOpen(false)
            const chain = editor.chain().focus().extendMarkRange('link')
            if (!hasSelection && text) {
              chain.insertContent({ type: 'text', text, marks: [{ type: 'link', attrs: { href } }] }).run()
            } else if (!hasSelection && !linkHref) {
              chain.insertContent({ type: 'text', text: href, marks: [{ type: 'link', attrs: { href } }] }).run()
            } else {
              chain.setLink({ href }).run()
            }
          }}
          onRemove={() => {
            setLinkOpen(false)
            editor.chain().focus().extendMarkRange('link').unsetLink().run()
          }}
        />
      )}
    </>
  )
}

/** The toolbar's buttons that are shown at its current width, in order. */
function visibleButtons(toolbar: HTMLElement): HTMLButtonElement[] {
  const all = Array.from(toolbar.querySelectorAll('button'))
  const shown = all.filter((button) => button.getClientRects().length > 0)
  // Nothing has a layout before the first paint (and never in jsdom): keep every button.
  return shown.length > 0 ? shown : all
}

interface ToolbarProps {
  editor: Editor
  onLink: () => void
  /** Present when the editor takes pictures. */
  onPicture?: () => void
}

/** How many of the toolbar's buttons fit beside the footer's other controls: all of them;
 * bold, italic, underline (and picture) with the rest under More; or only More. */
type Room = 'all' | 'some' | 'none'

/** The extra buttons that fold into More: lists, quote, link and clear. */
const FOLDING = 5

/**
 * The room the toolbar has in the footer it is portalled into, measured rather than guessed
 * from the width alone: the controls beside it differ by screen (Attach, Signature, Discard
 * in compose; Save under a signature) and a finger's 44 px buttons need far more space than
 * a mouse's, so a fixed breakpoint lets the buttons slide under their neighbours. `null`
 * until there is a layout to measure (and always in jsdom); the CSS breakpoint applies then.
 */
function useToolbarRoom(toolbarRef: React.RefObject<HTMLDivElement | null>, alwaysShown: number): Room | null {
  const [room, setRoom] = useState<Room | null>(null)
  useLayoutEffect(() => {
    const toolbar = toolbarRef.current
    const host = toolbar?.parentElement
    const bar = host?.parentElement
    if (!toolbar || !host || !bar) return
    const measure = () => {
      const button = visibleButtons(toolbar)[0]
      const size = button?.offsetWidth ?? 0
      if (bar.clientWidth === 0 || size === 0) {
        setRoom(null)
        return
      }
      const barStyle = getComputedStyle(bar)
      const barGap = parseFloat(barStyle.columnGap) || 0
      let free = bar.clientWidth - (parseFloat(barStyle.paddingLeft) || 0) - (parseFloat(barStyle.paddingRight) || 0)
      for (const child of Array.from(bar.children)) {
        if (child === host || !(child instanceof HTMLElement) || child.getClientRects().length === 0) continue
        free -= child.offsetWidth + barGap
      }
      const gap = parseFloat(getComputedStyle(toolbar).columnGap) || 0
      const fits = (buttons: number) => buttons * size + (buttons - 1) * gap <= free
      setRoom(fits(alwaysShown + FOLDING) ? 'all' : fits(alwaysShown + 1) ? 'some' : 'none')
    }
    measure()
    if (typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(measure)
    observer.observe(bar)
    // A neighbour that grows (Signature appearing in the Attach group) takes room too.
    for (const child of Array.from(bar.children)) if (child !== host) observer.observe(child)
    return () => observer.disconnect()
  }, [toolbarRef, alwaysShown])
  return room
}

/** Bold, italic and underline when there is room for them beside the footer's other
 * controls; lists, quote, link and clear when there is room for those too. Whatever
 * doesn't fit is under More. */
function Toolbar({ editor, onLink, onPicture }: ToolbarProps) {
  const t = useT()
  // The modifier as the platform names it: the Mac's symbol, else the language's word for Ctrl.
  const mod = IS_MAC ? '⌘' : t('compose.format.ctrlKey')
  const shift = t('compose.format.shiftKey')
  const state = useEditorState({
    editor,
    selector: ({ editor: e }) => ({
      bold: e.isActive('bold'),
      italic: e.isActive('italic'),
      underline: e.isActive('underline'),
      bulletList: e.isActive('bulletList'),
      orderedList: e.isActive('orderedList'),
      blockquote: e.isActive('blockquote'),
      link: e.isActive('link'),
      editable: e.isEditable,
    }),
  })
  const run = (fn: (chain: ReturnType<Editor['chain']>) => ReturnType<Editor['chain']>) => fn(editor.chain().focus()).run()
  const disabled = !state.editable
  const toolbarRef = useRef<HTMLDivElement>(null)
  const room = useToolbarRoom(toolbarRef, onPicture ? 4 : 3)
  // Before a measurement, the compose's own width decides (`@container`), as it would for a mouse.
  const baseClass = room === 'none' ? 'hidden' : 'flex items-center gap-0.5'
  const foldingClass =
    room === null ? 'hidden items-center gap-0.5 @sm:flex' : room === 'all' ? 'flex items-center gap-0.5' : 'hidden'
  const moreClass = room === null ? '@sm:hidden' : room === 'all' ? 'hidden' : undefined
  // One Tab stop for the whole toolbar; arrows, Home and End move between its buttons
  // (WAI-ARIA toolbar). Which buttons show depends on the compose's width, so the stop is
  // re-placed whenever the toolbar resizes.
  const current = useRef(0)
  useEffect(() => {
    const toolbar = toolbarRef.current
    if (toolbar === null) return
    const place = () => {
      const buttons = visibleButtons(toolbar)
      current.current = Math.min(current.current, Math.max(buttons.length - 1, 0))
      for (const button of toolbar.querySelectorAll('button')) button.tabIndex = -1
      if (buttons.length > 0) buttons[current.current].tabIndex = 0
    }
    place()
    if (typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(place)
    observer.observe(toolbar)
    return () => observer.disconnect()
  })

  function handleToolbarKeyDown(event: React.KeyboardEvent<HTMLDivElement>) {
    const buttons = visibleButtons(event.currentTarget)
    const from = buttons.indexOf(event.target as HTMLButtonElement)
    if (from === -1) return
    // The arrows follow what the eye sees: in a right-to-left page the next button is on the left.
    const rtl = getComputedStyle(event.currentTarget).direction === 'rtl'
    const next = rtl ? 'ArrowLeft' : 'ArrowRight'
    const previous = rtl ? 'ArrowRight' : 'ArrowLeft'
    const to =
      event.key === next ? (from + 1) % buttons.length
      : event.key === previous ? (from - 1 + buttons.length) % buttons.length
      : event.key === 'Home' ? 0
      : event.key === 'End' ? buttons.length - 1
      : -1
    if (to === -1) return
    event.preventDefault()
    buttons[from].tabIndex = -1
    buttons[to].tabIndex = 0
    buttons[to].focus()
    current.current = to
  }

  return (
    <div
      ref={toolbarRef}
      role="toolbar"
      aria-label={t('compose.format.toolbar')}
      onKeyDown={handleToolbarKeyDown}
      className="flex items-center gap-0.5"
    >
      <div className={baseClass}>
        <ToolbarToggle label={t('compose.format.bold')} keys={`${mod}B`} pressed={state.bold} disabled={disabled} onPressedChange={() => run((c) => c.toggleBold())}>
          <BoldIcon />
        </ToolbarToggle>
        <ToolbarToggle label={t('compose.format.italic')} keys={`${mod}I`} pressed={state.italic} disabled={disabled} onPressedChange={() => run((c) => c.toggleItalic())}>
          <ItalicIcon />
        </ToolbarToggle>
        <ToolbarToggle label={t('compose.format.underline')} keys={`${mod}U`} pressed={state.underline} disabled={disabled} onPressedChange={() => run((c) => c.toggleUnderline())}>
          <UnderlineIcon />
        </ToolbarToggle>
        {onPicture && (
          <ToolbarToggle label={t('compose.format.picture')} pressed={false} disabled={disabled} onPressedChange={onPicture}>
            <ImageIcon />
          </ToolbarToggle>
        )}
      </div>
      <div className={foldingClass}>
        <ToolbarToggle label={t('compose.format.bulletedList')} keys={`${mod}${shift}8`} pressed={state.bulletList} disabled={disabled} onPressedChange={() => run((c) => c.toggleBulletList())}>
          <ListIcon />
        </ToolbarToggle>
        <ToolbarToggle label={t('compose.format.numberedList')} keys={`${mod}${shift}7`} pressed={state.orderedList} disabled={disabled} onPressedChange={() => run((c) => c.toggleOrderedList())}>
          <ListOrderedIcon />
        </ToolbarToggle>
        <ToolbarToggle label={t('compose.format.quote')} pressed={state.blockquote} disabled={disabled} onPressedChange={() => run((c) => c.toggleBlockquote())}>
          <QuoteIcon />
        </ToolbarToggle>
        <ToolbarToggle label={t('compose.format.link')} keys={`${mod}K`} pressed={state.link} disabled={disabled} onPressedChange={onLink}>
          <LinkIcon />
        </ToolbarToggle>
        <ToolbarToggle label={t('compose.format.clear')} pressed={false} disabled={disabled} onPressedChange={() => run((c) => c.unsetAllMarks().clearNodes())}>
          <RemoveFormattingIcon />
        </ToolbarToggle>
      </div>
      <DropdownMenu>
        <DropdownMenuTrigger
          render={<Button type="button" variant="ghost" size="icon-sm" aria-label={t('compose.format.more')} disabled={disabled} className={cn('text-muted-foreground', moreClass)} />}
        >
          <MoreHorizontalIcon />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start">
          {room === 'none' && (
            <>
              <DropdownMenuItem onClick={() => run((c) => c.toggleBold())}>
                <BoldIcon /> {t('compose.format.bold')}
              </DropdownMenuItem>
              <DropdownMenuItem onClick={() => run((c) => c.toggleItalic())}>
                <ItalicIcon /> {t('compose.format.italic')}
              </DropdownMenuItem>
              <DropdownMenuItem onClick={() => run((c) => c.toggleUnderline())}>
                <UnderlineIcon /> {t('compose.format.underline')}
              </DropdownMenuItem>
              {onPicture && (
                <DropdownMenuItem onClick={onPicture}>
                  <ImageIcon /> {t('compose.format.picture')}
                </DropdownMenuItem>
              )}
              <DropdownMenuSeparator />
            </>
          )}
          <DropdownMenuItem onClick={() => run((c) => c.toggleBulletList())}>
            <ListIcon /> {t('compose.format.bulletedList')}
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => run((c) => c.toggleOrderedList())}>
            <ListOrderedIcon /> {t('compose.format.numberedList')}
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => run((c) => c.toggleBlockquote())}>
            <QuoteIcon /> {t('compose.format.quote')}
          </DropdownMenuItem>
          <DropdownMenuItem onClick={onLink}>
            <LinkIcon /> {t('compose.format.link')}
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => run((c) => c.unsetAllMarks().clearNodes())}>
            <RemoveFormattingIcon /> {t('compose.format.clear')}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  )
}

interface ToolbarToggleProps {
  label: string
  keys?: string
  pressed: boolean
  disabled: boolean
  onPressedChange: () => void
  children: React.ReactNode
}

function ToolbarToggle({ label, keys, pressed, disabled, onPressedChange, children }: ToolbarToggleProps) {
  const t = useT()
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Toggle
            aria-label={label}
            pressed={pressed}
            disabled={disabled}
            // Keep the selection: a mouse press would otherwise blur the editor first.
            onMouseDown={(event) => event.preventDefault()}
            onPressedChange={onPressedChange}
          />
        }
      >
        {children}
      </TooltipTrigger>
      <TooltipContent>{keys ? t('compose.format.withKeys', { label, keys }) : label}</TooltipContent>
    </Tooltip>
  )
}
