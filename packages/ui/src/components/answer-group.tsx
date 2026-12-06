/**
 * One plain question and its answers, one line each with what it means under it. An answer that
 * can't be chosen says why in its place. Nothing chosen (`null`) leaves every answer unchecked.
 * What an answer needs, its list or a warning, shows under it while it's chosen; anything else
 * comes after the answers.
 */
import { Fragment, useId, type ReactNode } from "react"

import { AnswerQuestionContext } from "../hooks/use-answer-question"
import { cn } from "../lib/utils"

export interface AnswerOption<A extends string> {
  value: A
  label: string
  detail?: string
  /** Why it can't be chosen; shown in place of `detail`. */
  unavailable?: string
  /** Shows under the answer while it is chosen: its list, or a warning it needs. */
  content?: ReactNode
}

/**
 * Native radios drawn as a ring, with a dot of the primary colour when chosen: the ring and dot
 * take the foreground and primary pair, so both read in light and dark themes.
 */
const RADIO =
  "mt-0.5 size-4 shrink-0 cursor-[inherit] appearance-none rounded-full border border-foreground/45 transition-colors outline-none dark:bg-input/30 checked:border-primary checked:bg-primary checked:shadow-[inset_0_0_0_3px_var(--primary-foreground)] dark:checked:bg-primary focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background disabled:opacity-50 pointer-coarse:size-5 pointer-coarse:checked:shadow-[inset_0_0_0_4px_var(--primary-foreground)]"

export function AnswerGroup<A extends string>({
  question,
  headingLevel = 2,
  hint,
  value,
  options,
  disabled = false,
  onChoose,
  children,
  className,
}: {
  question: string
  /** The question's heading level under the page's own headings. */
  headingLevel?: 2 | 3 | 4
  hint?: ReactNode
  value: A | null
  options: ReadonlyArray<AnswerOption<A>>
  disabled?: boolean
  onChoose: (answer: A) => void
  children?: ReactNode
  className?: string
}) {
  const id = useId()
  const Heading = `h${headingLevel}` as const
  const questionId = `${id}-question`
  return (
    <fieldset data-slot="answer-group" className={cn("flex min-w-0 flex-col gap-3", className)}>
      <legend className="contents">
        {/* A heading too, so questions are found and announced alike on every page. */}
        <Heading id={questionId} className="text-base font-semibold">
          {question}
        </Heading>
      </legend>
      {hint !== undefined && <div className="-mt-2 text-[0.8rem] text-muted-foreground">{hint}</div>}
      <div className="flex flex-col">
        {options.map((option) => {
          const detail = option.unavailable ?? option.detail
          const off = disabled || option.unavailable !== undefined
          return (
            <Fragment key={option.value}>
              <label className={cn("flex items-start gap-3 py-2", off ? "cursor-not-allowed" : "cursor-pointer")}>
                <input
                  type="radio"
                  name={id}
                  value={option.value}
                  checked={value === option.value}
                  disabled={off}
                  aria-labelledby={`${id}-${option.value}-label`}
                  aria-describedby={detail === undefined ? undefined : `${id}-${option.value}`}
                  className={RADIO}
                  onChange={() => onChoose(option.value)}
                />
                <span className={cn("flex min-w-0 flex-col gap-0.5 text-sm", off && "opacity-60")}>
                  <span id={`${id}-${option.value}-label`} className="font-medium">
                    {option.label}
                  </span>
                  {detail !== undefined && (
                    <span id={`${id}-${option.value}`} className="text-[0.8rem] text-muted-foreground">
                      {detail}
                    </span>
                  )}
                </span>
              </label>
              {value === option.value && option.content !== undefined && (
                <div className="flex flex-col gap-3 pb-2 ps-7">
                  <AnswerQuestionContext value={questionId}>{option.content}</AnswerQuestionContext>
                </div>
              )}
            </Fragment>
          )
        })}
      </div>
      <AnswerQuestionContext value={questionId}>{children}</AnswerQuestionContext>
    </fieldset>
  )
}
