import { createContext, useContext } from "react"

/** The id of the heading of the question (`AnswerGroup`) something sits under. */
export const AnswerQuestionContext = createContext<string | undefined>(undefined)

/** The heading id of the question this sits under, if any: a list under it names itself after
 * the question. */
export function useAnswerQuestion(): string | undefined {
  return useContext(AnswerQuestionContext)
}
