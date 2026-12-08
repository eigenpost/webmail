import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'
import { LoginForm } from './login-form'
import { ApiError } from '@eigenpost/api'

vi.mock('./use-session', () => ({
  useSession: () => ({
    session: { status: 'unauthenticated' },
    setAuthenticated: vi.fn(),
    setTwoFactorPending: vi.fn(),
    setUnauthenticated: vi.fn(),
    setTwoFactorEnabled: vi.fn(),
  }),
}))
vi.mock('@eigenpost/api', async () => {
  const actual = await vi.importActual<typeof import('@eigenpost/api')>('@eigenpost/api')
  return {
    ...actual,
    login: vi.fn(),
    getSession: vi.fn(),
    getAuthOptions: () =>
      Promise.resolve({ forgotPassword: false, providers: [], signIn: [], addAccount: [], turnstile: { siteKey: 'site-key' } }),
  }
})

import { login } from '@eigenpost/api'

const mockedLogin = vi.mocked(login)

// Stands in for Cloudflare's script: keeps the widget's callbacks so a test can answer as Cloudflare.
let solve: (token: string) => void = () => {}
const turnstile = {
  render: vi.fn((_el: HTMLElement, options: { sitekey: string; action: string; callback: (token: string) => void }) => {
    solve = options.callback
    return 'widget-1'
  }),
  reset: vi.fn(),
  remove: vi.fn(),
}

function renderForm() {
  render(
    <MemoryRouter initialEntries={['/login']}>
      <LoginForm />
    </MemoryRouter>,
  )
  fireEvent.change(screen.getByLabelText('Email'), { target: { value: 'alice@example.com' } })
  fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'hunter2' } })
}

describe('LoginForm with the human check on', () => {
  beforeEach(() => {
    window.turnstile = turnstile
    mockedLogin.mockReset()
    turnstile.render.mockClear()
    turnstile.reset.mockClear()
  })
  afterEach(() => {
    delete window.turnstile
  })

  it('waits for the check, then sends its token and spends it', async () => {
    mockedLogin.mockRejectedValueOnce(new ApiError({ status: 401, code: 'invalid_credentials', message: 'no' }))
    renderForm()

    await waitFor(() => expect(turnstile.render).toHaveBeenCalled())
    expect(turnstile.render.mock.calls[0][1]).toMatchObject({ sitekey: 'site-key', action: 'sign-in' })
    expect(screen.getByRole('button', { name: /sign in/i })).toBeDisabled()
    expect(screen.getByText("Checking you're not a robot…")).toBeInTheDocument()

    act(() => solve('token-1'))
    const button = screen.getByRole('button', { name: /sign in/i })
    expect(button).toBeEnabled()
    fireEvent.click(button)

    await waitFor(() => expect(turnstile.reset).toHaveBeenCalledWith('widget-1'))
    expect(mockedLogin).toHaveBeenCalledWith({ email: 'alice@example.com', password: 'hunter2', turnstileToken: 'token-1' })
    // The token is spent: the next try waits for a fresh one.
    expect(screen.getByRole('button', { name: /sign in/i })).toBeDisabled()
  })

  it('says so when the server refuses the check', async () => {
    mockedLogin.mockRejectedValueOnce(new ApiError({ status: 403, code: 'human_check_failed', message: 'no' }))
    renderForm()
    await waitFor(() => expect(turnstile.render).toHaveBeenCalled())
    act(() => solve('token-1'))
    fireEvent.click(screen.getByRole('button', { name: /sign in/i }))
    expect(await screen.findByText("We couldn't confirm you're human. Try again.")).toBeInTheDocument()
  })
})
