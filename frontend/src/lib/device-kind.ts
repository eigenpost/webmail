/** What the page runs on, as far as adding it as a device goes. */
export type DeviceKind = 'iphone' | 'ipad' | 'mac' | 'android-phone' | 'android-tablet' | 'computer'

/** Chromium's client hints, where the browser has them; Safari doesn't. */
interface UserAgentData {
  platform: string
  mobile: boolean
}

type Browser = Pick<Navigator, 'userAgent' | 'maxTouchPoints'> & { userAgentData?: UserAgentData }

export function deviceKind(browser: Browser = navigator): DeviceKind {
  const ua = browser.userAgent
  const hints = browser.userAgentData
  if (/iPhone|iPod/.test(ua)) return 'iphone'
  if (/iPad/.test(ua)) return 'ipad'
  if (hints?.platform === 'Android') return hints.mobile ? 'android-phone' : 'android-tablet'
  if (/Android/.test(ua)) return /Mobile/.test(ua) ? 'android-phone' : 'android-tablet'
  // iPadOS Safari asks for desktop pages as a Mac; only the touch screen tells it apart.
  if (/Macintosh/.test(ua)) return browser.maxTouchPoints > 1 ? 'ipad' : 'mac'
  return 'computer'
}

/** An iPhone, iPad or Mac: it installs a configuration profile. */
export function isApple(kind: DeviceKind): kind is 'iphone' | 'ipad' | 'mac' {
  return kind === 'iphone' || kind === 'ipad' || kind === 'mac'
}
