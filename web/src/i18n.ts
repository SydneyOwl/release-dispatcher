import { readonly, ref } from 'vue'
import { enApp } from './i18n-app'
import { enProjects } from './i18n-projects'

export type Locale = 'zh-CN' | 'en'

const preferenceKey = 'rd_locale'
const english: Record<string, string> = { ...enProjects, ...enApp }

function isLocale(value: string | null | undefined): value is Locale {
  return value === 'zh-CN' || value === 'en'
}

function savedLocale(): Locale {
  try {
    const cookie = document.cookie.split(';').map(part => part.trim()).find(part => part.startsWith(preferenceKey + '='))
    const saved = cookie?.slice(preferenceKey.length + 1)
    if (isLocale(saved)) return saved
  } catch {
    // Cookie access can be disabled.
  }

  try {
    const saved = localStorage.getItem(preferenceKey)
    if (isLocale(saved)) return saved
  } catch {
    // Storage access can be disabled.
  }

  return 'zh-CN'
}

const currentLocale = ref<Locale>(savedLocale())
export const locale = readonly(currentLocale)
if (typeof document !== 'undefined') document.documentElement.lang = currentLocale.value

export function setLocale(value: string) {
  if (!isLocale(value)) return
  currentLocale.value = value
  document.documentElement.lang = value
  try {
    localStorage.setItem(preferenceKey, value)
  } catch {
    // Language switching still works when storage is unavailable.
  }
  try {
    const secure = window.location.protocol === 'https:' ? '; Secure' : ''
    document.cookie = preferenceKey + '=' + value + '; Max-Age=31536000; Path=/; SameSite=Lax' + secure
  } catch {
    // The preference stays available to this page if cookies are disabled.
  }
}

export function t(source: string, values?: Record<string, string | number>): string {
  const translated = currentLocale.value === 'en' && Object.hasOwn(english, source) ? english[source] : source
  return values ? translated.replace(/\{([a-zA-Z]\w*)\}/g, (token, name: string) =>
    Object.hasOwn(values, name) ? String(values[name]) : token,
  ) : translated
}
