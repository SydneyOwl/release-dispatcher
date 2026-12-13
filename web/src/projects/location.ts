import { activityLabels, targetIDs, type ActivityFilters, type ProjectFilters, type ReleaseFilters } from './types'

export const tabs = [
  { id: 'releases', label: '版本发布' },
  { id: 'client', label: '客户端' },
  { id: 'backups', label: '设备备份' },
  { id: 'signing', label: '签名公钥' },
  { id: 'upload', label: 'CI 上传密钥' },
  { id: 'settings', label: '项目设置' },
] as const

export type Tab = typeof tabs[number]['id']
export const emptyReleaseFilters: ReleaseFilters = { q: '', status: '', source: '', sort: '' }
export const emptyActivityFilters: ActivityFilters = { project: '', action: '', from: '', to: '' }
export const emptyProjectFilters: ProjectFilters = { q: '', target: '', status: '' }

export interface Location {
  slug: string
  tab: Tab
  tag: string
  projectFilters: ProjectFilters
  projectOffset: number
  releaseFilters: ReleaseFilters
  offset: number
  credentialOffset: number
  credentialStatus: string
  backupDevice: string
  backupStatus: string
  activity: boolean
  globalSettings: boolean
  activityOffset: number
  activityFilters: ActivityFilters
}

function pageOffset(value: string | null) {
  const offset = Number(value)
  return Number.isInteger(offset) && offset > 0 && offset <= 1_000_000 ? offset : 0
}

function allowed(value: string | null, options: readonly string[]): string {
  return value && options.includes(value) ? value : ''
}

export function readLocation(): Location {
  const [path = '', query = ''] = window.location.hash.slice(1).split('?')
  const [, resource, slug, tab, tag] = path.split('/')
  const params = new URLSearchParams(query)
  const tagValue = (tab === 'releases' ? tag : undefined) ?? params.get('release') ?? ''
  return {
    slug: resource === 'projects' ? projectSlug(slug) : '',
    tab: tabs.find(item => item.id === tab)?.id ?? 'releases',
    tag: /^v[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}$/.test(tagValue) ? tagValue : '',
    projectFilters: {
      q: (params.get('projectQ') ?? '').slice(0, 80),
      target: allowed(params.get('target'), targetIDs),
      status: allowed(params.get('projectStatus'), ['archived']),
    },
    projectOffset: pageOffset(params.get('projects')),
    releaseFilters: {
      q: (params.get('q') ?? '').slice(0, 20),
      status: allowed(params.get('status'), ['draft', 'available', 'withdrawn']),
      source: allowed(params.get('source'), ['web', 'actions']),
      sort: allowed(params.get('sort'), ['build-asc', 'created']),
    },
    offset: pageOffset(params.get('offset')),
    credentialOffset: pageOffset(params.get('credentials')),
    credentialStatus: allowed(params.get('credentialStatus'), ['active', 'revoked']),
    backupDevice: tab === 'backups' && /^[A-Za-z0-9_-]{1,64}$/.test(tag ?? '') ? tag : '',
    backupStatus: allowed(params.get('backupStatus'), ['with', 'empty', 'revoked']),
    activity: resource === 'activity',
    globalSettings: resource === 'settings',
    activityOffset: pageOffset(params.get('events')),
    activityFilters: {
      project: projectSlug(params.get('eventProject')),
      action: allowed(params.get('action'), Object.keys(activityLabels)),
      from: dateValue(params.get('from')),
      to: dateValue(params.get('to')),
    },
  }
}

function projectSlug(value: string | null | undefined) {
  return value && /^[a-z0-9](?:[a-z0-9-]{0,34}[a-z0-9])?$/.test(value) ? value : ''
}

function dateValue(value: string | null) {
  return value && /^\d{4}-\d{2}-\d{2}$/.test(value) && Number.isFinite(Date.parse(value)) ? value : ''
}

export function localDay(value: string, end = false) {
  if (!value) return 0
  const date = new Date(`${value}T00:00:00`)
  if (end) date.setDate(date.getDate() + 1)
  return date.getTime() / 1000
}

export function queryString(values: Record<string, string | number>): string {
  const query = new URLSearchParams()
  for (const [key, value] of Object.entries(values)) {
    if (value) query.set(key, String(value))
  }
  return query.size ? `?${query.toString()}` : ''
}

export function locationHash(location: Location): string {
  const path = location.globalSettings ? '/settings' : location.activity ? '/activity' : location.slug ? `/projects/${location.slug}/${location.tab}` : '/'
  const detailID = location.tab === 'backups' ? location.backupDevice : location.tab === 'releases' ? location.tag : ''
  const detail = !location.globalSettings && !location.activity && location.slug && detailID ? `/${detailID}` : ''
  return `#${path}${detail}${queryString({
    projectQ: location.projectFilters.q, target: location.projectFilters.target, projectStatus: location.projectFilters.status, projects: location.projectOffset,
    ...(location.activity ? {
      events: location.activityOffset, eventProject: location.activityFilters.project, action: location.activityFilters.action,
      from: location.activityFilters.from, to: location.activityFilters.to,
    } : {}),
    credentialStatus: location.credentialStatus,
    backupStatus: location.tab === 'backups' && location.slug ? location.backupStatus : '',
    ...location.releaseFilters, offset: location.offset, credentials: location.credentialOffset,
    release: location.tab === 'releases' ? '' : location.tag,
  })}`
}
