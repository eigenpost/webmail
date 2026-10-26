/**
 * The original an HTML reply or forward quotes (specs/021 research R3). Compose provides
 * it; the editor's quote node shows it in a sandboxed frame. Kept out of the editor's
 * document, which holds only a placeholder, so the original's markup never passes
 * through the editor schema.
 */
import { createContext } from 'react'

export interface QuotedOriginal {
  /** The original's HTML as received (or as a reopened draft stored it); untrusted. */
  html: string
  /** Remote content was allowed for the original's message or sender (017). */
  allowRemote: boolean
  /** Normalized Content-ID → `data:` URL, to show its embedded pictures. */
  cidImages: ReadonlyMap<string, string>
  /** The attribution line above it ("On …, Bob wrote:"), which labels the fold. */
  header?: string
}

/** The placeholder attribute the editor writes where the quote goes. */
export const QUOTE_PLACEHOLDER_ATTR = 'data-imapio-quote'

/** The class of the sent quote, so a reopened draft finds it again. */
export const QUOTE_CLASS = 'imapio-quote'

export const QuoteContext = createContext<QuotedOriginal | null>(null)
