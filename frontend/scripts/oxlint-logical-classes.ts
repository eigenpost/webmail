// An oxlint plugin with one rule: no physical-direction Tailwind classes.
//
// Right-to-left languages flip the page through `dir="rtl"`, which only moves what is
// written in logical terms (`ms-`, `ps-`, `start-`, `text-start`, `border-s`, `rounded-s`…).
// A `ml-2` or `left-0` stays on the left and breaks the mirrored layout, so every class
// string in the source is checked for them.
//
// Physical classes stay allowed only where the side is physical by nature:
// - `left-1/2` with `-translate-x-1/2` centres an element, which is the same either way;
// - under `data-[side=left]` / `data-[side=right]`, a popup's own side as Base UI reports it
//   (an arrow or slide-in on the side it actually opened toward).

interface Node {
  type: string
}

interface StringLiteral extends Node {
  type: 'Literal'
  value: unknown
}

interface TemplateElement extends Node {
  type: 'TemplateElement'
  value: { raw: string; cooked: string | null }
}

interface Context {
  report(descriptor: { node: Node; message: string }): void
}

const VALUE = String.raw`(\d+(?:\.\d+)?|\d+/\d+|px|full|auto|\[.+\]|\(.+\))`
const SIDE = { l: 's', r: 'e', left: 'start', right: 'end' } as const
const CORNER = { l: 's', r: 'e', tl: 'ss', tr: 'se', bl: 'es', br: 'ee' } as const

// A physical utility and how to write it logically.
const PHYSICAL: [RegExp, (m: RegExpMatchArray) => string][] = [
  [new RegExp(`^(scroll-)?([mp])(l|r)-${VALUE}$`), (m) => `${m[1] ?? ''}${m[2]}${SIDE[m[3] as 'l' | 'r']}-${m[4]}`],
  [new RegExp(`^(left|right)-${VALUE}$`), (m) => `${SIDE[m[1] as 'left' | 'right']}-${m[2]}`],
  [/^(text|float|clear)-(left|right)$/, (m) => `${m[1]}-${SIDE[m[2] as 'left' | 'right']}`],
  [/^border-(l|r)(-.+)?$/, (m) => `border-${SIDE[m[1] as 'l' | 'r']}${m[2] ?? ''}`],
  [/^rounded-(l|r|tl|tr|bl|br)(-.+)?$/, (m) => `rounded-${CORNER[m[1] as keyof typeof CORNER]}${m[2] ?? ''}`],
  [/^slide-(in-from|out-to)-(left|right)(-.+)?$/, (m) => `slide-${m[1]}-${SIDE[m[2] as 'left' | 'right']}${m[3] ?? ''}`],
]

// Centring: `left-1/2` and `-translate-x-1/2` land in the middle in either direction.
const CENTRING = new Set(['left-1/2'])
const PHYSICAL_SIDE_VARIANT = /^data-\[side=(left|right)\]$/

/** Splits `md:hover:pl-2` after its last variant, leaving brackets whole. */
function splitVariants(token: string): { variants: string[]; utility: string } {
  const variants: string[] = []
  let depth = 0
  let start = 0
  for (let i = 0; i < token.length; i++) {
    const c = token[i]
    if (c === '[' || c === '(') depth++
    else if (c === ']' || c === ')') depth--
    else if (c === ':' && depth === 0) {
      variants.push(token.slice(start, i))
      start = i + 1
    }
  }
  return { variants, utility: token.slice(start) }
}

/** The logical class for a physical class token (variants kept), or null if it is fine. */
export function logicalClass(token: string): string | null {
  const { variants, utility } = splitVariants(token)
  if (variants.some((variant) => PHYSICAL_SIDE_VARIANT.test(variant))) return null
  const [, important = '', negative = '', bare, trailing = ''] = utility.match(/^(!?)(-?)(.*?)(!?)$/) ?? []
  if (bare === undefined || CENTRING.has(bare)) return null
  for (const [pattern, fix] of PHYSICAL) {
    const match = bare.match(pattern)
    if (match) return [...variants, `${important}${negative}${fix(match)}${trailing}`].join(':')
  }
  return null
}

function check(context: Context, node: Node, text: string) {
  for (const token of text.split(/\s+/)) {
    if (token === '') continue
    const logical = logicalClass(token)
    if (logical !== null) {
      context.report({
        node,
        message: `"${token}" is physical and won't mirror in right to left; use ${logical} instead.`,
      })
    }
  }
}

const plugin = {
  meta: { name: 'logical' },
  rules: {
    'logical-classes': {
      create(context: Context) {
        return {
          Literal(node: StringLiteral) {
            if (typeof node.value === 'string') check(context, node, node.value)
          },
          TemplateElement(node: TemplateElement) {
            check(context, node, node.value.cooked ?? node.value.raw)
          },
        }
      },
    },
  },
}

export default plugin
