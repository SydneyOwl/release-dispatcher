const desktopArtifact = {
  artifact: '产物文件', accept: '', builtin: false, verification: '',
}
export const platforms = {
  kindle: {
    name: 'Kindle Voyage', icon: 'K', artifact: 'ARM ELF', accept: '', builtin: true,
    verification: '校验 ARM ELF 格式及产物内置的版本和项目公钥。',
    otaHint: 'Kindle Voyage OTA 仅用于更新本项目作者编写的专用客户端。大多数用户无需配置。',
  },
  windows: { name: 'Windows', icon: 'W', ...desktopArtifact },
  linux: { name: 'Linux', icon: 'L', ...desktopArtifact },
  macos: { name: 'macOS', icon: 'M', ...desktopArtifact },
  android: { name: 'Android', icon: 'A', artifact: 'APK', accept: '.apk', builtin: true, verification: '校验 APK 的包名、架构、版本和签名证书。' },
  esp32: { name: 'ESP32', icon: 'E', artifact: '应用固件 .bin', accept: '.bin', builtin: true, verification: '校验 ESP32 应用镜像、芯片型号、分段、校验和及附带的 SHA-256。' },
} as const
export type Platform = keyof typeof platforms

export const architectures = {
  x64: 'x64', arm64: 'ARM64', armv7: 'ARMv7', x86: 'x86',
  esp32: 'ESP32', 'esp32-s2': 'ESP32-S2', 'esp32-s3': 'ESP32-S3',
  'esp32-c2': 'ESP32-C2', 'esp32-c3': 'ESP32-C3', 'esp32-c5': 'ESP32-C5',
  'esp32-c6': 'ESP32-C6', 'esp32-c61': 'ESP32-C61', 'esp32-h2': 'ESP32-H2', 'esp32-p4': 'ESP32-P4',
} as const
export const targets = {
  'kindle-voyage': { platform: 'kindle', arch: 'armv7' },
  'win-x64': { platform: 'windows', arch: 'x64' },
  'win-arm64': { platform: 'windows', arch: 'arm64' },
  'linux-x64': { platform: 'linux', arch: 'x64' },
  'linux-arm64': { platform: 'linux', arch: 'arm64' },
  'osx-arm64': { platform: 'macos', arch: 'arm64' },
  'osx-x64': { platform: 'macos', arch: 'x64' },
  'android-arm64': { platform: 'android', arch: 'arm64' },
  'android-arm': { platform: 'android', arch: 'armv7' },
  'android-x64': { platform: 'android', arch: 'x64' },
  'android-x86': { platform: 'android', arch: 'x86' },
  esp32: { platform: 'esp32', arch: 'esp32' },
  'esp32-s2': { platform: 'esp32', arch: 'esp32-s2' },
  'esp32-s3': { platform: 'esp32', arch: 'esp32-s3' },
  'esp32-c2': { platform: 'esp32', arch: 'esp32-c2' },
  'esp32-c3': { platform: 'esp32', arch: 'esp32-c3' },
  'esp32-c5': { platform: 'esp32', arch: 'esp32-c5' },
  'esp32-c6': { platform: 'esp32', arch: 'esp32-c6' },
  'esp32-c61': { platform: 'esp32', arch: 'esp32-c61' },
  'esp32-h2': { platform: 'esp32', arch: 'esp32-h2' },
  'esp32-p4': { platform: 'esp32', arch: 'esp32-p4' },
} as const satisfies Record<string, { platform: Platform; arch: keyof typeof architectures }>
export type Target = keyof typeof targets
export const targetIDs = Object.keys(targets) as Target[]

export function targetLabel(target: Target) {
  const { platform, arch } = targets[target]
  const name = platforms[platform].name
  if (platform === 'esp32') return architectures[arch]
  return platform === 'kindle' ? name : `${name} ${architectures[arch]}`
}

export function updateVariablePrefix(target: Target) {
  if (target === 'kindle-voyage') return 'KINDLE'
  if (target === 'android-arm64') return 'ANDROID'
  return target.toUpperCase().replaceAll('-', '_')
}

export interface Project {
  slug: string
  name: string
  target: Target
  signing: boolean
  signingRevokedAt?: number
  archivedAt: number | null
  verifyArtifacts: boolean
  artifactScriptSHA256?: string
  apkPackage?: string
  apkCertificate?: string
  backups: BackupSettings
}
export interface ReleaseReference { tag: string; build: number; published: number | null }
export interface GitHubArtifact { repository: string; runId: string; attempt: number; sha: string }
export interface GitHubRun {
  id: string
  runAttempt: number
  runNumber: number
  ref: string
  status: string
  conclusion: string
  createdAt: string
  linked?: boolean
}
export interface RecentGitHubRuns { configured: boolean; repository: string; items: GitHubRun[] }
export type CheckStatus = 'missing' | 'verified' | 'skipped' | 'required'
export const checkLabels: Record<CheckStatus, string> = {
  missing: '待上传', verified: '校验通过', skipped: '未启用校验', required: '需重新校验',
}
export interface ProjectOverview extends Project {
  hasBackups?: boolean
  current: ReleaseReference | null
  latestDraft: ReleaseReference | null
  draftCheck?: CheckStatus
  drafts: number
  available: number
  withdrawn: number
  lastPublished: number | null
}
export interface Release extends ReleaseReference {
  notes: string
  sha256: string
  md5?: string
  artifactName?: string
  size: number
  created: number
  uploadedAt?: number
  lastDownloadedAt: number | null
  withdrawn: number | null
  withdrawalReason?: string
  source: 'web' | 'actions'
  ciPlatform?: string
  check: CheckStatus
  draftRevision?: string
  signingFingerprint?: string
  githubArtifact?: GitHubArtifact
}
export interface ReleaseDetail extends Release {
  blockers: { code: string; message: string }[]
  artifactBaselineTags?: string[]
}
export interface ReleaseFilters { q: string; status: string; source: string; sort: string }
export interface ProjectFilters { q: string; target: string; status: string }
export type ProjectAction = 'deleteProject' | 'archiveProject' | 'restoreProject'
export type ReleaseAction = 'artifact' | 'publish' | 'withdraw' | 'notes' | 'deleteDraft'
export interface Page<T> { items: T[]; next: number | null }

export interface Credential {
  backupCount?: number
  id: string
  name: string
  note: string
  ciPlatform?: string
  created: number
  lastUsed: number | null
  revoked: number | null
  replacesName?: string
  rotationPending?: boolean
  replacementName?: string
  replacementUsed?: boolean
}
export type CredentialAction = 'credentialNote' | 'rotate' | 'completeRotation' | 'revoke'

export interface BackupSettings {
  enabled: boolean
  limitMiB: number
  keep: number
  dedupe: boolean
  autoClean: boolean
}

export interface Backup {
  id: string
  created: number
  size: number
  sha256: string
  filename: string
  contentType: string
  softwareVersion: string
  configVersion: string
  note: string
}

export interface BackupDevice {
  id: string
  name: string
  revoked: number | null
  latest: number | null
  softwareVersion: string
  count: number
  size: number
}

export interface BackupList extends Page<BackupDevice> {
  totals: { devices: number; withBackups: number; count: number; size: number }
}
export interface BackupHistory { device: Credential; items: Backup[] }

export interface SigningKey {
  fingerprint: string
  created: number | null
  revoked: number | null
}
export interface Signing extends SigningKey { pem: string; raw: string; algorithm: string }
export interface SigningImpact extends Page<ReleaseReference> {
  count: number
  version: string
  fingerprint: string
}

export interface Activity {
  id: number
  project: string
  at: number
  action: string
  source: 'web' | 'actions' | 'device'
  ciPlatform?: string
  actor: string
  actorId?: string
  subject: string
  subjectId?: string
  tag?: string
  result: 'success' | 'rejected'
  code?: string
}
export interface ActivityFilters { project: string; action: string; from: string; to: string }
export const activityLabels: Record<string, string> = {
  project_created: '新建项目',
  project_deleted: '删除项目',
  project_archived: '归档项目',
  project_restored: '恢复项目',
  settings_changed: '修改项目设置',
  backup_settings_changed: '修改备份设置',
  backup_uploaded: '上传备份',
  backup_duplicate: '跳过重复备份',
  backup_downloaded: '下载备份',
  backup_deleted: '删除备份',
  backup_pruned: '自动清理旧备份',
  draft_created: '新建草稿',
  draft_edited: '编辑草稿',
  draft_deleted: '删除草稿',
  artifact_uploaded: '上传产物',
  artifact_rejected: '拒绝产物',
  artifact_script_updated: '更新校验脚本',
  artifact_script_removed: '移除校验脚本',
  release_published: '发布版本',
  release_withdrawn: '下架版本',
  credential_created: '创建凭据',
  credential_edited: '编辑凭据',
  credential_revoked: '撤销凭据',
  credential_hidden: '删除已撤销凭据',
  rotation_started: '开始轮换上传 Key',
  rotation_completed: '完成轮换并撤销旧 Key',
  signing_created: '生成签名密钥',
  signing_revoked: '撤销签名密钥',
  share_created: '创建分享链接',
  share_revoked: '撤销分享链接',
}
