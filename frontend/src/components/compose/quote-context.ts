/**
 * The original a reply or forward quotes, HTML or plain text. Compose provides it; the editor's quote node shows an HTML one in a sandboxed
 * frame, a plain one as text. Kept out of the editor's document, which holds only a
 * placeholder, so the original's markup never passes through the editor schema.
 */
import { createContext } from 'react'

export interface QuotedOriginal {
  /** The original's HTML as received (or as a reopened draft stored it); untrusted. Empty
   * for a plain-text original (`text`). */
  html: string
  /** A plain-text original: the quote as plain compose writes it (`> ` lines
   * for a reply, the text for a forward), sent as editor HTML in place of the
   * placeholder, exactly as a plain quote opened in the editor would be. */
  text?: string
  /** Remote content was allowed for the original's message or sender. */
  allowRemote: boolean
  /** Normalized Content-ID → `data:` URL, to show its embedded pictures. */
  cidImages: ReadonlyMap<string, string>
}

/** The placeholder attribute the editor writes where the quote goes. */
export const QUOTE_PLACEHOLDER_ATTR = 'data-imapio-quote' // Stored name, kept from before the rename.

/** The class of the sent quote, so a reopened draft finds it again. */
export const QUOTE_CLASS = 'imapio-quote' // Stored name, kept from before the rename.

export const QuoteContext = createContext<QuotedOriginal | null>(null)
