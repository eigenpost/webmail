/** The screens after the code, in order; the code itself is the way in, not a step, and Ready is what follows the last. */
export const SETUP_STEPS = ['server', 'administrator', 'signin', 'hosts', 'brand', 'twoFactor'] as const
export type SetupScreen = 'code' | (typeof SETUP_STEPS)[number] | 'ready'
