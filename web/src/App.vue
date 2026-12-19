<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, reactive, ref } from 'vue'
import { APIError, request, upload } from './api'
import { fileSize } from './format'
import { locale, setLocale, t } from './i18n'
import ReleasePanel from './projects/ReleasePanel.vue'
import ActivityPanel from './projects/ActivityPanel.vue'
import CredentialsPanel from './projects/CredentialsPanel.vue'
import { clientKeysCSV, clientNames } from './projects/clientBatch'
import BackupPanel from './projects/BackupPanel.vue'
import type { BackupHistory, BackupList, BackupSettings } from './projects/types'
import SigningPanel from './projects/SigningPanel.vue'
import ProjectOverviewPanel from './projects/ProjectOverview.vue'
import ProjectSettings from './projects/ProjectSettings.vue'
import GlobalSettingsPanel from './GlobalSettingsPanel.vue'
import type { GlobalSettings } from './settings'
import { emptyActivityFilters, emptyProjectFilters, emptyReleaseFilters, localDay, locationHash, queryString, readLocation, tabs, type Location, type Tab } from './projects/location'
import { architectures, checkLabels, platforms, targetIDs, targetLabel, targets, updateVariablePrefix, type Activity, type ActivityFilters, type Credential, type Signing, type SigningImpact, type SigningKey, type Page, type Platform, type Project, type ProjectAction, type ProjectFilters, type ProjectOverview, type Release, type ReleaseDetail, type ReleaseFilters, type ReleaseReference, type Target } from './projects/types'

type Mode = ProjectAction | 'project' | 'verification' | 'backupSettings' | 'tag' | 'artifact' | 'publish' | 'withdraw' | 'notes' | 'deleteDraft' | 'credential' | 'batchClients' | 'credentialNote' | 'rotate' | 'completeRotation' | 'revoke' | 'sign' | 'revokeSigning' | 'public' | 'value' | 'security' | 'password'
interface IssuedCredential extends Credential { key: string }
interface Account { username: string; totp: boolean }
interface TotpSetup { secret: string; image: string }
type Feedback = string | Error | (() => string)

const tabActions: Record<Tab, string> = {
  releases: '新建草稿', client: '新建客户端', backups: '备份设置', signing: '生成密钥对', upload: '创建上传密钥', settings: '编辑设置',
}
const titles: Record<Mode, string> = {
  backupSettings: '设备备份设置',
  batchClients: '批量创建客户端',
  project: '新建项目', verification: '编辑项目设置', tag: '新建 Tag', artifact: '上传产物', publish: '确认发布', withdraw: '下架版本', notes: '编辑草稿说明', deleteDraft: '删除草稿',
  deleteProject: '删除项目', archiveProject: '归档项目', restoreProject: '恢复项目',
  credential: '创建凭据', credentialNote: '编辑备注', rotate: '轮换上传 Key', completeRotation: '确认完成轮换', revoke: '撤销凭据', sign: '生成项目签名密钥', revokeSigning: '撤销签名密钥', public: '项目签名公钥',
  value: '凭据已创建', security: '账号安全', password: '修改密码',
}

const account = ref<Account | null>(null)
const initial = ref(true)
const setupRequired = ref(false)
const setupCode = ref('')
const confirmPassword = ref('')
const authBusy = ref(false)
const authError = ref<Feedback>('')
const username = ref('')
const password = ref('')
const code = ref('')
const needsCode = ref(false)
const otpInput = ref<HTMLInputElement>()
const appError = ref<Feedback>('')
const notice = ref<Feedback>('')
const conflict = ref<Feedback>('')
const route = ref(readLocation())
const projects = ref<ProjectOverview[]>([])
const serverSettings = ref<GlobalSettings | null>(null)
const projectOffset = computed(() => route.value.projectOffset)
const nextProjects = ref<number | null>(null)
const selected = ref<ProjectOverview | null>(null)
const tab = computed(() => route.value.tab)
const overviewLink = computed(() => locationHash({ ...route.value, activity: false, globalSettings: false, slug: '', tag: '', offset: 0, credentialOffset: 0,
  credentialStatus: '', releaseFilters: emptyReleaseFilters }))
const settingsLink = computed(() => locationHash({ ...route.value, globalSettings: true, activity: false, slug: '', tag: '',
  tab: 'releases', offset: 0, credentialOffset: 0, credentialStatus: '', releaseFilters: emptyReleaseFilters }))
function activityLink(project = '') {
  return locationHash({ ...route.value, activity: true, globalSettings: false, slug: '', tag: '', offset: 0, credentialOffset: 0, credentialStatus: '',
    releaseFilters: emptyReleaseFilters, activityOffset: 0, activityFilters: { ...emptyActivityFilters, project },
  })
}
const projectViews = reactive(new Map<string, { filters: ReleaseFilters; offset: number }>())
const releases = ref<Release[]>([])
const credentials = ref<Credential[]>([])
const backupView = ref<BackupHistory | BackupList>()
const formBackups = ref<BackupSettings>()
const hidingCredential = ref('')
const credentialError = ref<Feedback>('')
const signing = ref<Signing | null>(null)
const signingHistory = ref<SigningKey[]>([])
const activities = ref<Activity[]>([])
const signingImpact = ref<SigningImpact | null>(null)
const impactOffset = ref(0)
const impactLoading = ref(false)
const confirmProject = ref('')
let impactGeneration = 0
const detail = ref<ReleaseDetail | null>(null)
const offset = computed(() => route.value.offset)
const page = computed(() => route.value.activity ? route.value.activityOffset : tab.value === 'releases' ? offset.value : route.value.credentialOffset)
const nextItems = ref<number | null>(null)
const loading = ref(false)
let loadGeneration = 0
// Reloading the view already on screen keeps its panels mounted, so in-flight child work and focus survive.
const viewKey = (view: Location) => [view.globalSettings, view.activity, view.slug, view.tab, view.tag, view.backupDevice].join('|')
const loadedView = ref('')
const showContent = computed(() => !appError.value && (!loading.value || loadedView.value === viewKey(route.value)))
const dialog = ref<HTMLDialogElement>()
const mode = ref<Mode>('project')
const projectConfirmationRequired = computed(() => mode.value === 'deleteProject' || mode.value === 'archiveProject')
const modalBusy = ref(false)
const modalError = ref<Feedback>('')
const formName = ref('')
const credentialNote = ref('')
const credentialPlatform = ref('')
const formSlug = ref('')
const formTarget = ref<Target>('kindle-voyage')
const formPlatform = computed<Platform>({
  get: () => targets[formTarget.value].platform,
  set: value => {
    const firstTarget = targetIDs.find(target => targets[target].platform === value)
    if (firstTarget) formTarget.value = firstTarget
  },
})
const formArchitectures = computed(() => targetIDs.filter(target => targets[target].platform === formPlatform.value))
const formVerifyArtifacts = ref(false)
const configureAPK = computed(() => formPlatform.value === 'android' && formVerifyArtifacts.value)
const formPackage = ref('')
const formFingerprint = ref('')
const formTag = ref('')
const formBuild = ref<number>()
const formNotes = ref('')
const formConfigureScript = ref(false)
const formScriptInput = ref<HTMLInputElement>()
const formScriptFile = ref<File>()
const formScriptSHA256 = ref('')
const removeScript = ref(false)
const withdrawalReason = ref('')
const preview = ref<{ next: ReleaseReference | null } | null>(null)
const previewLoading = ref(false)
let previewGeneration = 0
const formFile = ref<File>()
const artifactInput = ref<HTMLInputElement>()
const draggingFile = ref(false)
const selectedCredential = ref<Credential | null>(null)
const visibleKey = ref('')
const defaultClientBatch = () => ({ numbered: true, prefix: t('设备'), start: 1, count: 10, list: '' })
const batchForm = ref(defaultClientBatch())
const batchNames = computed(() => clientNames(batchForm.value))
const batchKeys = ref<IssuedCredential[]>([])
const batchExported = ref(false)
const isRotation = ref(false)
const kindleClientConfig = computed(() => selected.value?.target === 'kindle-voyage' && credentialKind.value === 'client' && visibleKey.value
  ? `update_url=${window.location.origin}\nupdate_project=${selected.value.slug}\nupdate_client_key=${visibleKey.value}` : '')
const currentPassword = ref('')
const currentCode = ref('')
const newPassword = ref('')
const confirmNewPassword = ref('')
const totpSetup = ref<TotpSetup | null>(null)
const copied = ref('')
const percentage = ref(0)
let uploadCancellation: AbortController | undefined

const basePath = computed(() => `/projects/${route.value.slug}`)
const credentialKind = computed(() => tab.value === 'upload' ? 'upload' : 'client')
const editingUploadCredential = computed(() => mode.value === 'credentialNote' && credentialKind.value === 'upload')
const selectedPlatform = computed(() => selected.value && targets[selected.value.target].platform)
const selectedArtifact = computed(() => selectedPlatform.value ? platforms[selectedPlatform.value] : null)
const artifactUploadMiB = computed(() => serverSettings.value?.values.desktopUploadMiB)
const credentialHint = computed(() => {
  const target = selected.value?.target
  if (!target) return ''
  if (tab.value === 'upload') {
    const name = `${updateVariablePrefix(target)}_UPDATE_UPLOAD_KEY`
    return t('将密钥保存在 CI 平台的机密变量中。GitHub Actions 使用 Secret {name}。', { name })
  }
  if (target === 'android-arm64') return t('到 Android 启动页的齿轮「凭据设置」保存此凭据。')
  if (target === 'kindle-voyage') return t(platforms.kindle.otaHint)
  return t('使用此 Client Key 调用项目的更新和下载接口。')
})

function errorFeedback(error: unknown): Feedback {
  if (error instanceof Error && error.name === 'TimeoutError') return '请求超时，请重试。'
  if (error instanceof TypeError) return '无法连接升级服务，请检查网络。'
  return error instanceof Error ? error : '操作失败，请重试。'
}

function feedbackText(feedback: Feedback): string {
  if (feedback instanceof APIError) return feedback.localizedMessage()
  if (typeof feedback === 'function') return feedback()
  return t(feedback instanceof Error ? feedback.message : feedback)
}

function loggedOut() {
  loadGeneration++
  loading.value = false
  loadedView.value = ''
  account.value = null
  projects.value = []
  serverSettings.value = null
  notice.value = ''
  conflict.value = ''
  appError.value = ''
  selected.value = null
  releases.value = []
  credentials.value = []
  backupView.value = undefined
  activities.value = []
  signingHistory.value = []
  signing.value = null
  detail.value = null
  password.value = ''
  code.value = ''
  needsCode.value = false
  if (dialog.value?.open) dialog.value.close()
}

function expired(error: unknown): boolean {
  if (error instanceof APIError && error.code === 'login_required') {
    loggedOut()
    authError.value = error
    return true
  }
  return false
}

async function createAdministrator() {
  if (authBusy.value) return
  authError.value = ''
  if (password.value !== confirmPassword.value) {
    authError.value = '两次输入的密码不一致。'
    return
  }
  authBusy.value = true
  try {
    account.value = await request<Account>('/setup', 'POST', {
      username: username.value.trim(), password: password.value, code: setupCode.value.trim(),
    })
    setupRequired.value = false
  } catch (error) {
    if (error instanceof APIError && error.code === 'already_initialized') setupRequired.value = false
    authError.value = errorFeedback(error)
  } finally {
    password.value = ''
    confirmPassword.value = ''
    setupCode.value = ''
    authBusy.value = false
  }
  if (account.value) await loadWorkspace()
}

async function signIn() {
  if (authBusy.value) return
  authBusy.value = true
  authError.value = ''
  try {
    account.value = await request<Account>('/login', 'POST', { username: username.value.trim(), password: password.value, code: code.value })
    password.value = ''
    code.value = ''
    needsCode.value = false
    await loadWorkspace()
  } catch (error) {
    if (error instanceof APIError && error.code === 'setup_required') {
      setupRequired.value = true
      password.value = ''
      code.value = ''
    } else if (error instanceof APIError && error.code === 'totp_required') {
      needsCode.value = true
      await nextTick()
      otpInput.value?.focus()
    } else {
      authError.value = errorFeedback(error)
    }
  } finally { authBusy.value = false }
}

async function signOut() {
  authBusy.value = true
  try {
    await request('/session', 'DELETE')
    loggedOut()
  } catch (error) {
    if (!expired(error)) appError.value = errorFeedback(error)
  } finally { authBusy.value = false }
}

function link(slug: string, tag = '') {
  const lastView = projectViews.get(slug)
  return locationHash({
    ...route.value, activity: false, globalSettings: false, slug, tab: 'releases', tag, credentialOffset: 0, credentialStatus: '',
    releaseFilters: lastView?.filters ?? emptyReleaseFilters, offset: lastView?.offset ?? 0,
  })
}

function currentReleaseLink(tag: string) {
  return link(route.value.slug, tag)
}

function goPage(offset: number) {
  if (route.value.activity) return go({ activityOffset: offset })
  return tab.value === 'releases' ? go({ offset }) : go({ credentialOffset: offset })
}

function go(patch: Partial<Location>, replace = false) {
  const next = { ...route.value, ...patch }
  const hash = locationHash(next)
  if (hash !== window.location.hash) {
    if (replace) window.history.replaceState(null, '', hash)
    else window.history.pushState(null, '', hash)
  }
  route.value = next
  notice.value = ''
  conflict.value = ''
  return loadWorkspace()
}

function fromHistory() {
  // A one-time credential must only close through the dialog's own buttons.
  if (modalBusy.value || (dialog.value?.open && mode.value === 'value')) {
    window.history.replaceState(null, '', locationHash(route.value))
    return
  }
  if (dialog.value?.open) close()
  route.value = readLocation()
  notice.value = ''
  conflict.value = ''
  if (account.value) void loadWorkspace()
}

function filterProjects(filters: ProjectFilters) {
  return go({ projectFilters: filters, projectOffset: 0 })
}

function filterActivity(filters: ActivityFilters) {
  return go({ activityFilters: filters, activityOffset: 0 })
}

function filterReleases(filters: ReleaseFilters) {
  return go({ releaseFilters: filters, offset: 0 })
}

onMounted(async () => {
  window.addEventListener('hashchange', fromHistory)
  try {
    const setup = await request<{ required: boolean }>('/setup')
    setupRequired.value = setup.required
    if (setup.required) return
    account.value = await request<Account>('/session')
    await loadWorkspace()
  } catch (error) {
    if (!(error instanceof APIError && error.status === 401)) authError.value = errorFeedback(error)
  } finally { initial.value = false }
})
onUnmounted(() => window.removeEventListener('hashchange', fromHistory))

async function loadWorkspace() {
  const view = route.value
  const id = ++loadGeneration
  loading.value = true
  appError.value = ''
  credentialError.value = ''
  if (loadedView.value !== viewKey(view)) detail.value = null
  nextItems.value = null
  if (!view.slug || selected.value?.slug !== view.slug) selected.value = null
  try {
    if ((!view.slug && !view.activity && !view.globalSettings) || !projects.value.length) {
      const params = queryString({ ...view.projectFilters, offset: view.projectOffset })
      const page = await request<Page<ProjectOverview>>(`/projects${params}`)
      if (id !== loadGeneration) return
      projects.value = page.items
      nextProjects.value = page.next
    }
    if (view.globalSettings || (view.slug && (!serverSettings.value || view.tab === 'settings'))) {
      const config = await request<GlobalSettings>('/settings')
      if (id !== loadGeneration) return
      serverSettings.value = config
      if (view.globalSettings) return
    }
    if (view.activity) {
      const filters = view.activityFilters
      const params = queryString({ project: filters.project, action: filters.action, from: localDay(filters.from),
        to: localDay(filters.to, true), offset: view.activityOffset })
      const page = await request<Page<Activity>>(`/activity${params}`)
      if (id !== loadGeneration) return
      activities.value = page.items
      nextItems.value = page.next
      return
    }
    if (!view.slug) return
    projectViews.set(view.slug, { filters: view.releaseFilters, offset: view.offset })
    const path = `/projects/${view.slug}`
    const project = await request<ProjectOverview>(path)
    if (id !== loadGeneration) return
    selected.value = project
    updateProject(project)
    if (view.tab === 'releases') {
      if (view.tag) {
        const entry = await request<ReleaseDetail>(`${path}/releases/${view.tag}`)
        if (id === loadGeneration) detail.value = entry
      } else {
        const params = queryString({ ...view.releaseFilters, offset: view.offset })
        const page = await request<Page<Release>>(`${path}/releases${params}`)
        if (id !== loadGeneration) return
        releases.value = page.items
        nextItems.value = page.next
      }
    } else if (view.tab === 'backups') {
      const suffix = view.backupDevice ? `/${view.backupDevice}` : queryString({ offset: view.credentialOffset, status: view.backupStatus })
      const data = await request<BackupList | BackupHistory>(`${path}/backups${suffix}`)
      if (id !== loadGeneration) return
      backupView.value = data
      nextItems.value = 'next' in data ? data.next : null
    } else if (view.tab === 'signing' || view.tab === 'settings') {
      const [key, history] = await Promise.all([
        project.signing ? request<Signing>(`${path}/signing`) : null,
        view.tab === 'signing' ? request<Page<SigningKey>>(`${path}/signing/history?offset=${view.credentialOffset}`) : null,
      ])
      if (id !== loadGeneration) return
      signing.value = key
      signingHistory.value = history?.items ?? []
      nextItems.value = history?.next ?? null
    } else {
      const params = queryString({ offset: view.credentialOffset, status: view.credentialStatus })
      const page = await request<Page<Credential>>(`${path}/credentials/${view.tab}${params}`)
      if (id !== loadGeneration) return
      credentials.value = page.items
      nextItems.value = page.next
    }
  } catch (error) {
    if (id === loadGeneration && !expired(error)) appError.value = errorFeedback(error)
  } finally {
    if (id === loadGeneration) {
      loading.value = false
      loadedView.value = appError.value ? '' : viewKey(view)
    }
  }
}

function updateProject(updated: Project) {
  // The server omits cleared optional fields, so drop stale values before merging.
  const cleared = { signingRevokedAt: undefined, artifactScriptSHA256: undefined, apkPackage: undefined, apkCertificate: undefined }
  if (selected.value?.slug === updated.slug) selected.value = { ...selected.value, ...cleared, ...updated }
  projects.value = projects.value.map(project => project.slug === updated.slug ? { ...project, ...cleared, ...updated } : project)
}

function markArtifactVerified(slug: string, version: Release) {
  if (selected.value?.slug !== slug) return
  const matches = (entry: Release) => entry.tag === version.tag && entry.sha256 === version.sha256
  releases.value = releases.value.map(entry => matches(entry) ? { ...entry, check: 'verified' } : entry)
  if (detail.value && matches(detail.value)) {
    detail.value = {
      ...detail.value,
      check: 'verified',
      blockers: detail.value.blockers.filter(item => item.code !== 'artifact_check_required' && item.code !== 'artifact_unavailable'),
    }
    if (!version.md5) void loadWorkspace()
  }
}

function selectTab(value: Tab) {
  if (tab.value === value) return
  return go({ tab: value, credentialOffset: 0, credentialStatus: '', backupDevice: '', backupStatus: '' })
}

async function hideCredential(credential: Credential) {
  if (hidingCredential.value || credential.revoked === null) return
  const slug = route.value.slug
  const kind = credentialKind.value
  const onList = () => route.value.slug === slug && tab.value === kind
  hidingCredential.value = credential.id
  credentialError.value = ''
  try {
    await request(`/projects/${slug}/credentials/${kind}/${credential.id}/hide`, 'POST')
    if (!onList()) return
    await loadWorkspace()
    if (onList() && !appError.value && !credentials.value.length && route.value.credentialOffset) {
      await go({ credentialOffset: Math.max(0, route.value.credentialOffset - 50) }, true)
    }
    if (onList() && !appError.value) notice.value = '凭据已从列表删除。'
  } catch (error) {
    if (!expired(error) && onList()) credentialError.value = errorFeedback(error)
  } finally {
    hidingCredential.value = ''
  }
}

function resetDialog() {
  modalError.value = ''
  visibleKey.value = ''
  batchKeys.value = []
  batchExported.value = false
  batchForm.value = defaultClientBatch()
  credentialNote.value = ''
  credentialPlatform.value = ''
  isRotation.value = false
  confirmProject.value = ''
  signingImpact.value = null
  impactLoading.value = false
  impactOffset.value = 0
  impactGeneration++
  formFile.value = undefined
  draggingFile.value = false
  formConfigureScript.value = false
  formScriptFile.value = undefined
  formScriptSHA256.value = ''
  removeScript.value = false
  currentPassword.value = ''
  currentCode.value = ''
  newPassword.value = ''
  confirmNewPassword.value = ''
  totpSetup.value = null
  copied.value = ''
  withdrawalReason.value = ''
  preview.value = null
  previewLoading.value = false
  previewGeneration++
}

// Suggests the next patch after the newest known version: the pushed release or the latest draft.
function suggestedTag() {
  const versions = [selected.value?.current?.tag, selected.value?.latestDraft?.tag]
    .map(tag => /^v(\d+)\.(\d+)\.(\d+)$/.exec(tag ?? '')?.slice(1).map(Number))
    .filter(parts => parts !== undefined)
    .sort((a, b) => b[0] - a[0] || b[1] - a[1] || b[2] - a[2])
  const newest = versions[0]
  return newest && newest[2] < 999 ? `v${newest[0]}.${newest[1]}.${newest[2] + 1}` : ''
}

function open(value: Mode, credential?: Credential) {
  // Dialogs that act on the loaded view wait for it; creating a project and account security do not depend on it.
  if (modalBusy.value || (loading.value && value !== 'project' && value !== 'security')) return
  resetDialog()
  formName.value = ''
  formSlug.value = ''
  const project = value === 'verification' ? selected.value : null
  if (value === 'backupSettings' && selected.value) formBackups.value = { ...selected.value.backups }
  if (project) formName.value = project.name
  formTarget.value = project?.target ?? 'kindle-voyage'
  formVerifyArtifacts.value = project?.verifyArtifacts ?? false
  formScriptSHA256.value = project?.artifactScriptSHA256 ?? ''
  formConfigureScript.value = Boolean(formScriptSHA256.value)
  formPackage.value = project?.apkPackage ?? ''
  formFingerprint.value = project?.apkCertificate ?? ''
  formTag.value = value === 'tag' ? suggestedTag() : ''
  formBuild.value = undefined
  formNotes.value = value === 'notes' ? detail.value?.notes ?? '' : ''
  selectedCredential.value = credential ?? null
  if (credential && value === 'rotate') formName.value = t('{name}（新）', { name: credential.name.slice(0, 70) })
  if (credential && (value === 'credentialNote' || value === 'rotate')) {
    credentialNote.value = credential.note
    credentialPlatform.value = credential.ciPlatform ?? ''
  }
  percentage.value = 0
  mode.value = value
  notice.value = ''
  conflict.value = ''
  dialog.value?.showModal()
  if (value === 'project' && !serverSettings.value) {
    void request<GlobalSettings>('/settings').then(config => {
      serverSettings.value ??= config
    }).catch(expired)
  }
  if (value === 'withdraw') void loadWithdrawalPreview()
  if (value === 'revokeSigning') void loadSigningImpact(0)
}

async function loadWithdrawalPreview() {
  const version = detail.value
  if (!version) return
  const id = ++previewGeneration
  previewLoading.value = true
  preview.value = null
  try {
    const next = await request<{ next: ReleaseReference | null }>(`${basePath.value}/releases/${version.tag}/withdraw`)
    if (id === previewGeneration) preview.value = next
  } catch (error) {
    if (id === previewGeneration && !expired(error)) modalError.value = errorFeedback(error)
  } finally {
    if (id === previewGeneration) previewLoading.value = false
  }
}

async function loadSigningImpact(offset: number) {
  if (!signing.value) return
  const id = ++impactGeneration
  impactLoading.value = true
  try {
    const impact = await request<SigningImpact>(`${basePath.value}/signing/impact?offset=${offset}`)
    if (id !== impactGeneration) return
    if (impact.fingerprint !== signing.value?.fingerprint) {
      signingImpact.value = null
      modalError.value = '签名密钥已变更，请关闭窗口并刷新页面。'
      return
    }
    if (offset && signingImpact.value?.version !== impact.version) {
      signingImpact.value = null
      confirmProject.value = ''
      modalError.value = '受影响版本已变更，已重新加载第一页。'
      await loadSigningImpact(0)
      return
    }
    signingImpact.value = impact
    impactOffset.value = offset
  } catch (error) {
    if (id === impactGeneration && !expired(error)) {
      signingImpact.value = null
      modalError.value = errorFeedback(error)
    }
  } finally {
    if (id === impactGeneration) impactLoading.value = false
  }
}

function primaryAction() {
  open(tab.value === 'releases' ? 'tag' : tab.value === 'signing' ? 'sign' : tab.value === 'settings' ? 'verification' : 'credential')
}

function close() {
  if (batchKeys.value.length && !batchExported.value &&
      !window.confirm(t('尚未导出 Client Key。关闭后无法再次查看或导出，仍要关闭吗？'))) return
  dialog.value?.close()
}

function openPasswordChange() {
  resetDialog()
  mode.value = 'password'
}

function selectFile(event: Event) {
  formFile.value = (event.target as HTMLInputElement).files?.[0]
}

function dropFile(event: DragEvent) {
  draggingFile.value = false
  const file = event.dataTransfer?.files[0]
  if (!file || modalBusy.value || !artifactInput.value) return
  // Put the file into the input as well, so its required check and name display follow.
  const transfer = new DataTransfer()
  transfer.items.add(file)
  artifactInput.value.files = transfer.files
  formFile.value = file
}

function selectScript(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (file) {
    formScriptFile.value = file
    removeScript.value = false
    modalError.value = ''
  }
}

async function readProjectScript(file?: File) {
  if (!file) return { source: undefined, timeout: 25_000 }
  const config = await request<GlobalSettings>('/settings')
  serverSettings.value = config
  const { scriptSourceKiB, scriptSeconds } = config.values
  if (!file.size || file.size > scriptSourceKiB * 1024) throw new Error(t('请选择 1 字节至 {size} KiB 的 Lua 文件。', { size: scriptSourceKiB }))
  const bytes = await file.arrayBuffer()
  let source: string
  try {
    source = new TextDecoder('utf-8', { fatal: true }).decode(bytes)
  } catch {
    throw new Error('Lua 文件须使用 UTF-8 编码。')
  }
  if (!source.trim()) throw new Error('Lua 文件不能为空。')
  return { source, timeout: 25_000 + scriptSeconds * 1000 }
}

async function installTotp() {
  modalBusy.value = true
  modalError.value = ''
  try { totpSetup.value = await request<TotpSetup>('/totp/setup', 'POST') }
  catch (error) { if (!expired(error)) modalError.value = errorFeedback(error) }
  finally { modalBusy.value = false }
}

async function copy(value: string, label: string) {
  try {
    await navigator.clipboard.writeText(value)
    copied.value = label
  } catch { modalError.value = '无法访问剪贴板，可手动选中并复制。' }
}

function downloadFile(filename: string, file: Blob) {
  const url = URL.createObjectURL(file)
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  link.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

function downloadPublicKey() {
  if (!signing.value || !selected.value) return
  downloadFile(`${selected.value.slug}-public.pem`, new Blob([signing.value.pem], { type: 'application/x-pem-file' }))
}

function exportClientKeys() {
  const file = new Blob([clientKeysCSV(batchKeys.value)], { type: 'text/csv;charset=utf-8' })
  downloadFile(`${route.value.slug}-client-keys-${batchKeys.value[0].created}.csv`, file)
  batchExported.value = true
}

async function saveModal() {
  if (modalBusy.value || mode.value === 'value') return
  modalBusy.value = true
  modalError.value = ''
  const base = basePath.value
  const version = detail.value
  const credentialPath = `${base}/credentials/${credentialKind.value}`
  const platform = credentialPlatform.value.trim()
  const ciPlatform = credentialKind.value === 'upload' && platform !== (selectedCredential.value?.ciPlatform ?? '')
    ? platform : undefined
  const scriptFile = formConfigureScript.value ? formScriptFile.value : undefined
  const verification = {
    verifyArtifacts: platforms[formPlatform.value].builtin && formVerifyArtifacts.value,
    apkPackage: configureAPK.value ? formPackage.value.trim() : undefined,
    apkCertificate: configureAPK.value ? formFingerprint.value.trim() : undefined,
  }
  let message: Feedback = ''
  try {
    switch (mode.value) {
      case 'project': {
        const script = await readProjectScript(scriptFile)
        const project = await request<Project>('/projects', 'POST', {
          name: formName.value, slug: formSlug.value.trim(), target: formTarget.value,
          ...verification, artifactScript: script.source,
        }, script.timeout)
        projects.value = []
        await go({ activity: false, globalSettings: false, slug: project.slug, tab: 'signing', tag: '', offset: 0, credentialOffset: 0, credentialStatus: '', releaseFilters: emptyReleaseFilters,
          projectOffset: 0, projectFilters: emptyProjectFilters })
        message = '项目已创建。下一步可以生成签名密钥。'
        break
      }
      case 'deleteProject':
      case 'archiveProject':
      case 'restoreProject': {
        const project = selected.value
        if (!project || (projectConfirmationRequired.value && confirmProject.value !== project.slug)) return
        if (mode.value === 'deleteProject') {
          await request(base, 'DELETE', { confirmProject: confirmProject.value })
          projectViews.delete(project.slug)
          message = '项目已删除。'
        } else {
          const archived = mode.value === 'archiveProject'
          await request(`${base}/archive`, 'PUT', { archived, confirmProject: confirmProject.value })
          message = archived ? '项目已归档。可在项目总览切换到「已归档」查看。' : '项目已恢复。'
        }
        projects.value = []
        await go({ slug: '', tag: '', projectOffset: 0, projectFilters: emptyProjectFilters }, true)
        break
      }
      case 'backupSettings': {
        if (!selected.value || !formBackups.value) return
        const backups = await request<BackupSettings>(`${base}/backup-settings`, 'PUT', formBackups.value)
        updateProject({ ...selected.value, backups })
        message = '备份设置已保存。'
        break
      }
      case 'verification': {
        const script = await readProjectScript(scriptFile)
        const source = formScriptSHA256.value && (!formConfigureScript.value || removeScript.value) ? '' : script.source
        const artifactScript = source === undefined ? undefined : { source, expectedSHA256: formScriptSHA256.value }
        const updated = await request<Project>(`${base}/artifact-verification`, 'PUT', { name: formName.value, ...verification, artifactScript }, script.timeout)
        updateProject(updated)
        message = '项目设置已保存。'
        break
      }
      case 'tag': {
        const entry = await request<Release>(`${base}/releases`, 'POST', { tag: formTag.value.trim(), notes: formNotes.value, build: formBuild.value || 0 })
        await go({ tag: entry.tag })
        message = '草稿已创建，可以上传产物。'
        break
      }
      case 'artifact': {
        if (!formFile.value || !version || !selectedArtifact.value) return
        const file = formFile.value
        // Create the controller first: the cancel button appears as soon as the dialog is busy.
        uploadCancellation = new AbortController()
        const config = await request<GlobalSettings>('/settings', 'GET', undefined, 25_000, uploadCancellation.signal)
        serverSettings.value = config
        const limit = config.values.desktopUploadMiB * 1024 * 1024
        if (file.size < 1 || file.size > limit) {
          modalError.value = () => t('请选择 1 字节至 {size} 的产物。', { size: fileSize(limit) })
          return
        }
        percentage.value = 0
        const scriptBudget = selected.value?.artifactScriptSHA256 ? config.values.scriptSeconds * 1000 : 0
        await upload<Release>(`${base}/releases/${version.tag}/artifact`, file, version.sha256, value => percentage.value = value,
          uploadCancellation.signal, version.draftRevision, scriptBudget)
        await loadWorkspace()
        message = '产物已上传。'
        break
      }
      case 'publish':
        if (!version) return
        await request(`${base}/releases/${version.tag}/publish`, 'POST', { sha256: version.sha256, draftRevision: version.draftRevision ?? '' })
        await loadWorkspace()
        message = () => t('{tag} 已发布。', { tag: version.tag })
        break
      case 'notes':
        if (!version) return
        await request(`${base}/releases/${version.tag}`, 'PUT', { notes: formNotes.value, draftRevision: version.draftRevision ?? '' })
        await loadWorkspace()
        message = '草稿说明已保存。'
        break
      case 'deleteDraft':
        if (!version) return
        await request(`${base}/releases/${version.tag}`, 'DELETE', { draftRevision: version.draftRevision ?? '' })
        await go({ tag: '' }, true)
        if (!appError.value && !releases.value.length && offset.value) await go({ offset: Math.max(0, offset.value - 50) }, true)
        message = () => t('{tag} 草稿已删除。', { tag: version.tag })
        break
      case 'withdraw':
        if (!version || !preview.value) return
        await request<Release>(`${base}/releases/${version.tag}/withdraw`, 'POST', {
          reason: withdrawalReason.value, expectedNextTag: preview.value.next?.tag ?? '',
        })
        await loadWorkspace()
        message = () => t('{tag} 已下架。', { tag: version.tag })
        break
      case 'batchClients': {
        if (batchForm.value.numbered && !batchForm.value.prefix.trim()) {
          modalError.value = '请填写名称前缀。'
          return
        }
        const names = batchNames.value
        if (!names.length || names.length > 100) {
          modalError.value = '每批可创建 1–100 个客户端。'
          return
        }
        const created = await request<{ items: IssuedCredential[] }>(`${base}/credentials/client/batch`, 'POST', {
          names, note: credentialNote.value,
        })
        batchKeys.value = created.items
        mode.value = 'value'
        void go({ credentialOffset: 0, credentialStatus: '' }, true)
        return
      }
      case 'rotate':
      case 'credential': {
        isRotation.value = mode.value === 'rotate'
        const created = await request<IssuedCredential>(credentialPath, 'POST', {
          name: formName.value, note: credentialNote.value, ciPlatform, replacesId: isRotation.value ? selectedCredential.value?.id : undefined,
        })
        visibleKey.value = created.key
        mode.value = 'value'
        void go({ credentialOffset: 0, credentialStatus: '' }, true)
        return
      }
      case 'credentialNote':
        if (!selectedCredential.value) return
        await request(`${credentialPath}/${selectedCredential.value.id}`, 'PUT', { note: credentialNote.value, ciPlatform })
        await loadWorkspace()
        message = editingUploadCredential.value ? '上传密钥设置已保存。' : '凭据备注已保存。'
        break
      case 'completeRotation':
        if (!selectedCredential.value) return
        await request(`${credentialPath}/${selectedCredential.value.id}/complete-rotation`, 'POST')
        await loadWorkspace()
        message = '轮换已完成，旧 Key 已撤销。'
        break
      case 'revoke':
        if (!selectedCredential.value) return
        await request(`${credentialPath}/${selectedCredential.value.id}`, 'DELETE')
        await loadWorkspace()
        message = '凭据已撤销。'
        break
      case 'sign':
        signing.value = await request<Signing>(`${base}/signing`, 'POST')
        if (selected.value) updateProject({ ...selected.value, signing: true, signingRevokedAt: undefined })
        message = '签名密钥已生成。'
        break
      case 'revokeSigning': {
        if (!signing.value || !signingImpact.value || confirmProject.value !== selected.value?.slug) return
        await request<Project>(`${base}/signing`, 'DELETE', {
          publicKey: signing.value.raw, confirmProject: confirmProject.value, impact: signingImpact.value.version,
        })
        await loadWorkspace()
        message = '签名密钥已撤销，该项目在架版本已下架。'
        break
      }
      case 'security':
        if (!account.value) return
        account.value = await request<Account>(`/totp/${account.value.totp ? 'disable' : 'enable'}`, 'POST', { password: currentPassword.value, code: currentCode.value })
        message = account.value.totp ? '两步验证已启用。' : '两步验证已关闭。'
        break
      case 'password':
        if (newPassword.value !== confirmNewPassword.value) {
          modalError.value = '两次输入的新密码不一致。'
          return
        }
        await request('/password', 'POST', { currentPassword: currentPassword.value, newPassword: newPassword.value, code: currentCode.value })
        message = '密码已修改，其他设备上的登录已退出。'
        break
    }
    close()
    notice.value = message
  } catch (error) {
    if (!expired(error)) {
      modalError.value = errorFeedback(error)
      if (error instanceof APIError && error.code === 'withdrawal_preview_changed') await loadWithdrawalPreview()
      if (error instanceof APIError && error.code === 'signing_impact_changed') {
        confirmProject.value = ''
        signingImpact.value = null
        await loadSigningImpact(0)
      }
      if (error instanceof APIError && ['draft_changed', 'artifact_changed', 'immutable_release', 'artifact_settings_changed', 'artifact_script_changed', 'project_has_releases', 'project_has_backups', 'project_archived'].includes(error.code)) {
        close()
        await loadWorkspace()
        if (!appError.value) conflict.value = errorFeedback(error)
      }
    }
  } finally {
    uploadCancellation = undefined
    modalBusy.value = false
  }
}
</script>

<template>
  <header class="topbar">
    <div class="brand"><span class="mark" aria-hidden="true">↥</span><span>Release Dispatcher</span></div>
    <div class="actions">
      <select class="locale-select" :aria-label="t('语言')" :value="locale" @change="setLocale(($event.target as HTMLSelectElement).value)">
        <option value="zh-CN" lang="zh-CN">简体中文</option>
        <option value="en" lang="en">English</option>
      </select>
      <template v-if="account">
        <button class="quiet account-button" @click="open('security')">{{ account.username }}<span class="account-label"> · {{ t('账号安全') }}</span></button>
        <button class="quiet" :disabled="authBusy" @click="signOut">{{ t('退出') }}</button>
      </template>
    </div>
  </header>
  <div v-if="initial" class="login-stage"><p role="status">{{ t('正在打开更新中心…') }}</p></div>
  <main v-else-if="setupRequired" class="login-stage">
    <form class="login-card" @submit.prevent="createAdministrator">
      <h1>{{ t('创建管理员') }}</h1>
      <p class="muted">{{ t('从容器启动日志复制最新的初始化码，填写后创建账号。初始化码有效期为 10 分钟，过期后重启容器即可获取新码。') }}</p>
      <code>docker compose logs dispatcher</code>
      <label>{{ t('初始化码') }}<input v-model.trim="setupCode" type="password" autocomplete="off" spellcheck="false" maxlength="43" required></label>
      <label>{{ t('用户名') }}<input v-model.trim="username" name="username" autocomplete="username" pattern="[A-Za-z0-9_.\-]{1,64}" maxlength="64" required></label>
      <label>{{ t('密码') }}<input v-model="password" type="password" autocomplete="new-password" minlength="14" maxlength="256" required></label>
      <label>{{ t('确认密码') }}<input v-model="confirmPassword" type="password" autocomplete="new-password" minlength="14" maxlength="256" required></label>
      <p v-if="authError" class="error" role="alert">{{ feedbackText(authError) }}</p>
      <button class="primary" :disabled="authBusy">{{ authBusy ? t('正在创建…') : t('创建管理员') }}</button>
    </form>
  </main>
  <main v-else-if="!account" class="login-stage">
    <form class="login-card" @submit.prevent="signIn">
      <h1>{{ t('登录更新中心') }}</h1>
      <template v-if="!needsCode">
        <label>{{ t('账号') }}<input v-model="username" name="username" autocomplete="username" maxlength="64" required autofocus></label>
        <label>{{ t('密码') }}<input v-model="password" name="password" type="password" autocomplete="current-password" maxlength="256" required></label>
      </template>
      <template v-else>
        <p class="muted">{{ t('请输入验证器里的六位验证码。') }}</p>
        <label>{{ t('两步验证码') }}<input ref="otpInput" v-model="code" inputmode="numeric" autocomplete="one-time-code" pattern="[0-9]{6}" maxlength="6" required></label>
      </template>
      <p v-if="authError" class="error" role="alert">{{ feedbackText(authError) }}</p>
      <button class="primary" :disabled="authBusy">{{ authBusy ? t('正在验证…') : needsCode ? t('验证并登录') : t('登录') }}</button>
      <button v-if="needsCode" type="button" class="quiet" :disabled="authBusy" @click="needsCode = false; password = ''; code = ''; authError = ''">{{ t('返回账号登录') }}</button>
    </form>
  </main>
  <div v-else class="workspace">
    <aside class="sidebar" :aria-label="t('项目导航')">
      <div class="workspace-nav">
        <a class="overview-link" :href="overviewLink" :aria-current="!route.slug && !route.activity && !route.globalSettings ? 'page' : undefined"><span class="nav-symbol nav-grid" aria-hidden="true"></span>{{ t('项目总览') }}</a>
        <a class="overview-link" :href="activityLink()" :aria-current="route.activity ? 'page' : undefined"><span class="nav-symbol nav-history" aria-hidden="true"></span>{{ t('操作记录') }}</a>
        <a class="overview-link" :href="settingsLink" :aria-current="route.globalSettings ? 'page' : undefined"><span class="nav-symbol nav-settings" aria-hidden="true"></span>{{ t('全局设置') }}</a>
      </div>
      <div class="sidebar-head"><span>{{ t('项目') }}</span><button type="button" class="add" :aria-label="t('新建项目')" @click="open('project')">＋</button></div>
      <nav class="project-list">
        <a v-for="project in projects" :key="project.slug" :href="link(project.slug)" :aria-current="route.slug === project.slug ? 'page' : undefined">
          <span class="project-icon" :class="targets[project.target].platform" aria-hidden="true">{{ platforms[targets[project.target].platform].icon }}</span>{{ project.name }}
        </a>
      </nav>
    </aside>
    <main class="main">
      <div v-if="appError" class="error error-banner" role="alert">
        {{ feedbackText(appError) }}
        <button class="quiet" @click="loadWorkspace">{{ t('重试') }}</button>
        <button v-if="route.tag && route.tab === 'releases'" class="quiet" @click="go({ tag: '' }, true)">{{ t('返回版本列表') }}</button>
        <button v-if="route.backupDevice && route.tab === 'backups'" class="quiet" @click="go({ backupDevice: '' }, true)">{{ t('返回设备列表') }}</button>
      </div>
      <p v-if="notice" class="notice" role="status">{{ feedbackText(notice) }}</p>
      <p v-if="conflict" class="error error-banner" role="alert">{{ feedbackText(conflict) }}</p>
      <p v-if="loading" class="loading-status muted" role="status">{{ t('正在加载…') }}</p>
      <template v-if="route.globalSettings">
        <GlobalSettingsPanel v-if="serverSettings && showContent" :config="serverSettings"
                             @saved="serverSettings = $event" @reload="loadWorkspace" @login-required="expired" />
      </template>
      <template v-else-if="route.activity && showContent">
        <ActivityPanel :items="activities" :filters="route.activityFilters" :release-link="link" :projects="projects" @filter="filterActivity" @refresh="loadWorkspace" />
        <div v-if="page || nextItems !== null" class="pages actions">
          <button v-if="page" class="outline" @click="goPage(Math.max(0, page - 50))">{{ t('上一页') }}</button>
          <span class="muted">{{ t('第 {page} 页', { page: Math.floor(page / 50) + 1 }) }}</span>
          <button v-if="nextItems !== null" class="outline" @click="goPage(nextItems)">{{ t('下一页') }}</button>
        </div>
      </template>
      <template v-else-if="!route.slug && showContent">
        <ProjectOverviewPanel :projects="projects" :filters="route.projectFilters" :link="link" @filter="filterProjects" @create="open('project')" />
        <div v-if="projectOffset || nextProjects !== null" class="pages actions">
          <button v-if="projectOffset" class="outline" @click="go({ projectOffset: Math.max(0, projectOffset - 50) })">{{ t('上一页') }}</button>
          <span class="muted">{{ t('第 {page} 页', { page: Math.floor(projectOffset / 50) + 1 }) }}</span>
          <button v-if="nextProjects !== null" class="outline" @click="go({ projectOffset: nextProjects })">{{ t('下一页') }}</button>
        </div>
      </template>
      <template v-else-if="selected">
        <p class="breadcrumb"><a :href="overviewLink">{{ t('项目总览') }}</a> <span aria-hidden="true">›</span> {{ selected.name }}</p>
        <div class="project-header">
          <div><h1>{{ selected.name }}</h1><div class="project-meta"><span class="target">{{ targetLabel(selected.target) }}</span><code>{{ selected.slug }}</code><span v-if="selected.archivedAt" class="status closed">{{ t('已归档') }}</span></div></div>
          <div class="actions">
            <a class="outline action-link" :href="activityLink(selected.slug)">{{ t('操作记录') }}</a>
            <button v-if="tab === 'client'" class="outline" :disabled="loading" @click="open('batchClients')">{{ t('批量创建客户端') }}</button>
            <button v-if="tab !== 'settings' && tab !== 'backups' && (tab !== 'releases' || !route.tag) && (tab !== 'signing' || !selected.signing)" class="primary" :disabled="loading" @click="primaryAction">＋ {{ t(tabActions[tab]) }}</button>
          </div>
        </div>
        <nav class="tabs" :aria-label="t('项目管理')">
          <button v-for="item in tabs" :key="item.id" :aria-pressed="tab === item.id" @click="selectTab(item.id)">{{ t(item.label) }}</button>
        </nav>
        <template v-if="showContent">
          <ReleasePanel v-if="tab === 'releases'" :project="selected" :releases="releases" :detail="detail"
                        :filters="route.releaseFilters" :link="currentReleaseLink" :current-tag="selected.current?.tag"
                        @filter="filterReleases" @back="go({ tag: '' })" @signing="selectTab('signing')" @settings="selectTab('settings')" @action="open($event)"
                        @verified="markArtifactVerified" @login-required="expired" />
          <ProjectSettings v-else-if="tab === 'settings'" :project="selected" :public-key="signing?.raw" :limits="serverSettings?.values" @edit="open('verification')"
                           @backup-settings="open('backupSettings')" @backups="selectTab('backups')"
                           @clients="selectTab('client')" @upload="selectTab('upload')" @signing="selectTab('signing')" @lifecycle="open($event)" @login-required="expired" />
          <BackupPanel v-else-if="tab === 'backups' && backupView" :key="selected.slug + '/' + route.backupDevice"
                       :project="selected" :data="backupView" :status="route.backupStatus"
                       @settings="open('backupSettings')" @refresh="loadWorkspace" @login-required="expired"
                       @device="go({ backupDevice: $event })" @filter="go({ backupStatus: $event, credentialOffset: 0 })" />
          <SigningPanel v-else-if="tab === 'signing'" :project="selected" :signing="signing" :history="signingHistory"
                        @export="open('public')" @revoke="open('revokeSigning')" @settings="selectTab('settings')" />
          <CredentialsPanel v-else :kind="credentialKind" :credentials="credentials" :status="route.credentialStatus"
                            :hiding="hidingCredential" :error="feedbackText(credentialError)"
                            @backups="go({ tab: 'backups', backupDevice: $event, backupStatus: '', credentialOffset: 0, credentialStatus: '' })"
                            @filter="go({ credentialStatus: $event, credentialOffset: 0 })" @refresh="loadWorkspace" @action="open" @hide="hideCredential" />
          <div v-if="(tab !== 'releases' || !route.tag) && (tab !== 'backups' || !route.backupDevice) && (page || nextItems !== null)" class="pages actions">
            <button v-if="page" class="outline" @click="goPage(Math.max(0, page - 50))">{{ t('上一页') }}</button>
            <span class="muted">{{ t('第 {page} 页', { page: Math.floor(page / 50) + 1 }) }}</span>
            <button v-if="nextItems !== null" class="outline" @click="goPage(nextItems)">{{ t('下一页') }}</button>
          </div>
        </template>
      </template>
    </main>
  </div>

  <dialog ref="dialog" aria-labelledby="dialog-title" @close="resetDialog" @cancel="(modalBusy || mode === 'value') && $event.preventDefault()">
    <div class="dialog-head"><h2 id="dialog-title">{{ t(mode === 'credential' ? tabActions[tab] : editingUploadCredential ? '编辑上传密钥' : titles[mode]) }}</h2><button type="button" class="quiet" :disabled="modalBusy" :aria-label="t('关闭')" @click="close">×</button></div>
    <form @submit.prevent="saveModal">
      <fieldset :disabled="modalBusy" class="dialog-form">
        <template v-if="mode === 'project' || mode === 'verification'">
          <label>{{ t('项目名称') }}<input v-model="formName" :placeholder="t('例如 我的应用')" maxlength="80" required></label>
          <template v-if="mode === 'project'">
            <label>{{ t('项目标识') }}<input v-model="formSlug" :placeholder="t('例如 my-app')" pattern="[a-z0-9](?:[a-z0-9\-]{0,34}[a-z0-9])?" maxlength="36" required></label>
            <label>{{ t('平台') }}
              <select v-model="formPlatform" :aria-describedby="formPlatform === 'kindle' ? 'kindle-ota-hint' : undefined">
                <option v-for="(platform, value) in platforms" :key="value" :value="value">{{ t(platform.name) }}</option>
              </select>
            </label>
            <p v-if="formPlatform === 'kindle'" id="kindle-ota-hint" class="muted">{{ t(platforms.kindle.otaHint) }}</p>
            <label>{{ t(formPlatform === 'esp32' ? '芯片型号' : '架构') }}<select v-model="formTarget"><option v-for="target in formArchitectures" :key="target" :value="target">{{ architectures[targets[target].arch] }}</option></select></label>
          </template>
          <template v-if="platforms[formPlatform].builtin">
            <label class="checkbox-label">
              <input v-model="formVerifyArtifacts" type="checkbox" :aria-describedby="formVerifyArtifacts ? 'verification-hint' : undefined">
              {{ t('启用内置产物校验') }}
            </label>
            <p v-if="formVerifyArtifacts" id="verification-hint" class="muted">{{ t(platforms[formPlatform].verification) }}</p>
          </template>
          <template v-if="configureAPK">
            <label>{{ t('Android 包名') }}<input v-model="formPackage" placeholder="com.CompanyName.OwlAssistant" maxlength="255" required></label>
            <label>{{ t('APK 签名证书 SHA-256') }}<input v-model="formFingerprint" :placeholder="t('64 位十六进制指纹')" maxlength="95" required></label>
            <p class="muted">{{ t('填写当前发布所用 Android 签名证书的指纹。') }}</p>
          </template>
          <div class="project-script-field">
            <label class="checkbox-label">
              <input v-model="formConfigureScript" type="checkbox">
              {{ t('配置 Lua 校验脚本') }}
            </label>
            <template v-if="formConfigureScript">
              <p class="muted">{{ serverSettings ? t('UTF-8 Lua 文件，最多 {size} KiB。', { size: serverSettings.values.scriptSourceKiB }) : t('UTF-8 Lua 文件。') }}</p>
              <input ref="formScriptInput" type="file" accept=".lua" hidden @change="selectScript">
              <p v-if="formScriptFile" class="script-file-name" role="status">{{ t('已选择 {filename}', { filename: formScriptFile.name }) }}</p>
              <p v-else-if="removeScript" class="muted" role="status">{{ t('保存后将移除当前脚本。') }}</p>
              <p v-else-if="formScriptSHA256" class="muted">{{ t('已配置脚本。') }}</p>
              <div class="actions">
                <button type="button" class="outline" @click="formScriptInput?.click()">{{ formScriptFile ? t('换一个文件') : formScriptSHA256 && !removeScript ? t('替换脚本') : t('选择 Lua 文件') }}</button>
                <button v-if="formScriptFile" type="button" class="quiet" @click="formScriptFile = undefined">{{ t('取消选择') }}</button>
                <button v-else-if="removeScript" type="button" class="quiet" @click="removeScript = false">{{ t('撤销移除') }}</button>
                <button v-else-if="formScriptSHA256" type="button" class="quiet" @click="removeScript = true">{{ t('移除脚本') }}</button>
              </div>
            </template>
            <p v-else-if="formScriptSHA256" class="muted" role="status">{{ t('保存后将移除当前脚本。') }}</p>
          </div>
        </template>
        <template v-else-if="projectConfirmationRequired">
          <p v-if="mode === 'deleteProject'">{{ t('删除「{name}」会永久移除项目、草稿、关联产物和凭据。', { name: selected?.name ?? '' }) }}</p>
          <p v-else>{{ t('归档「{name}」会暂停发布、设备更新、分享下载及设备备份和恢复。历史记录仍会保留。', { name: selected?.name ?? '' }) }}</p>
          <label>{{ t('输入项目标识 {project} 确认', { project: selected?.slug ?? '' }) }}
            <input v-model="confirmProject" autocomplete="off" spellcheck="false" maxlength="36" required>
          </label>
        </template>
        <p v-else-if="mode === 'restoreProject'">{{ t('恢复「{name}」后，设备可以获取在架版本，仍有效的分享链接也会恢复下载。', { name: selected?.name ?? '' }) }}</p>
        <template v-else-if="mode === 'tag'">
          <label>{{ t('版本 Tag') }}<input v-model="formTag" placeholder="v1.2.3" pattern="v(0|[1-9][0-9]{0,2})[.](0|[1-9][0-9]{0,2})[.](0|[1-9][0-9]{0,2})" required></label>
          <label v-if="selectedPlatform === 'android'">Android versionCode<input v-model.number="formBuild" type="number" min="1" max="2100000000" required></label>
          <label>{{ t('更新说明（可选）') }}<textarea v-model="formNotes" rows="3" maxlength="400"></textarea></label>
        </template>
        <template v-else-if="mode === 'artifact'">
          <p class="muted">{{ detail?.tag }} · {{ t(selectedArtifact?.artifact ?? '') }}<template v-if="artifactUploadMiB"> · {{ t('上限 {size} MiB', { size: artifactUploadMiB }) }}</template></p>
          <div class="drop-zone" :class="{ dragging: draggingFile }" @dragenter.prevent="draggingFile = !modalBusy" @dragover.prevent
               @dragleave="draggingFile = false" @drop.prevent="dropFile">
            <label>{{ t('选择产物') }}<input ref="artifactInput" type="file" :accept="selectedArtifact?.accept || undefined" required @change="selectFile"></label>
            <p class="muted">{{ t('也可以把文件拖到这里。') }}</p>
          </div>
          <template v-if="modalBusy">
            <progress :value="percentage" max="100" :aria-label="t('上传进度')"></progress>
            <p class="muted" role="status">{{ percentage === 100 ? t('正在处理产物…') : t('上传中 {percent}%', { percent: percentage }) }}</p>
          </template>
        </template>
        <template v-else-if="mode === 'publish' && detail">
          <p>{{ t('发布 {tag} 后，项目客户端即可获取新版本。发布后的产物无法替换，请最后核对一次。', { tag: detail.tag }) }}</p>
          <dl>
            <dt>Tag</dt><dd>{{ detail.tag }}</dd>
            <dt>{{ t('构建号') }}</dt><dd>{{ detail.build }}</dd>
            <dt>{{ t('产物') }}</dt><dd>{{ detail.artifactName || t(selectedArtifact?.artifact ?? '') }} · {{ fileSize(detail.size) }}</dd>
            <dt>SHA-256</dt><dd><code :title="detail.sha256">{{ detail.sha256.slice(0, 12) }}…</code></dd>
            <dt>{{ t('产物校验') }}</dt><dd>{{ t(checkLabels[detail.check]) }}</dd>
            <dt>{{ t('更新说明') }}</dt><dd class="release-notes">{{ detail.notes || t('未填写') }}</dd>
          </dl>
        </template>
        <label v-else-if="mode === 'notes'">{{ t('更新说明') }}<textarea v-model="formNotes" maxlength="400" rows="5"></textarea></label>
        <p v-else-if="mode === 'deleteDraft'">{{ t('删除 {tag} 的草稿和产物关联。删除后可重新使用此 Tag 和构建号。', { tag: detail?.tag ?? '' }) }}</p>
        <template v-else-if="mode === 'withdraw'">
          <p>{{ t('下架 {tag} 后，该版本立即停止分发。已经安装的设备可继续使用，需要更高的构建号才能升级。', { tag: detail?.tag ?? '' }) }}</p>
          <p v-if="previewLoading" class="muted" role="status">{{ t('正在确认下架后的可用版本…') }}</p>
          <div v-else-if="preview" class="withdrawal-preview">
            <strong>{{ t('下架后设备可检查到') }}</strong>
            <p v-if="preview.next">{{ t('{tag} · 构建 {build}', { tag: preview.next.tag, build: preview.next.build }) }}</p>
            <p v-else>{{ t('无可用版本') }}</p>
          </div>
          <button v-else type="button" class="outline" @click="modalError = ''; loadWithdrawalPreview()">{{ t('重试预览') }}</button>
          <label>{{ t('下架原因（可选）') }}<textarea v-model="withdrawalReason" rows="3" maxlength="240"></textarea></label>
        </template>
        <template v-else-if="mode === 'backupSettings' && formBackups">
          <p>{{ t('一设备一 Key。多台设备共用同一个 Client Key 时，会共用备份历史。') }}</p>
          <label class="checkbox-label"><input v-model="formBackups.enabled" type="checkbox">{{ t('启用设备备份') }}</label>
          <p class="muted">{{ t('关闭后暂停设备上传和恢复，保留历史备份。') }}</p>
          <label>{{ t('单份大小上限（1–16 MiB）') }}<input v-model.number="formBackups.limitMiB" type="number" min="1" max="16" required></label>
          <label>{{ t('每台设备保留数量（1–20 份）') }}<input v-model.number="formBackups.keep" type="number" min="1" max="20" required></label>
          <p class="muted">{{ t('大小上限仅限制新上传的文件。调低数量不会立即删除已有备份。') }}</p>
          <label class="checkbox-label"><input v-model="formBackups.dedupe" type="checkbox">{{ t('跳过重复备份') }}</label>
          <p class="muted">{{ t('本次内容与最近一份相同时，沿用原备份。') }}</p>
          <label class="checkbox-label"><input v-model="formBackups.autoClean" type="checkbox">{{ t('自动清理旧备份') }}</label>
          <p class="muted">{{ t('新增备份后清理超出上限的最早记录。关闭后，达到上限时拒绝新备份。') }}</p>
        </template>
        <template v-else-if="mode === 'credential' || mode === 'batchClients' || mode === 'rotate' || mode === 'credentialNote'">
          <p v-if="mode === 'rotate'">{{ t('先为「{name}」创建替换 Key，旧 Key 会继续生效。', { name: selectedCredential?.name ?? '' }) }}</p>
          <p v-else-if="mode === 'credentialNote'">{{ selectedCredential?.name }}</p>
          <template v-if="mode === 'batchClients'">
            <label>{{ t('命名方式') }}
              <select v-model="batchForm.numbered">
                <option :value="true">{{ t('按编号生成') }}</option>
                <option :value="false">{{ t('粘贴名称列表') }}</option>
              </select>
            </label>
            <template v-if="batchForm.numbered">
              <label>{{ t('名称前缀') }}<input v-model="batchForm.prefix" maxlength="76" required></label>
              <div class="batch-numbers">
                <label>{{ t('起始编号') }}<input v-model.number="batchForm.start" type="number" min="1" max="999999" required></label>
                <label>{{ t('创建数量（1–100）') }}<input v-model.number="batchForm.count" type="number" min="1" max="100" required></label>
              </div>
              <p v-if="batchNames.length" class="muted batch-preview">
                {{ batchNames[0] }}<template v-if="batchNames.length > 1"> … {{ batchNames.at(-1) }}</template>
              </p>
            </template>
            <template v-else>
              <label>{{ t('客户端名称（每行一个）') }}<textarea v-model="batchForm.list" rows="5" spellcheck="false" required></textarea></label>
              <p class="muted">{{ t('已填写 {count} 个名称，最多 100 个。空行会被忽略。', { count: batchNames.length }) }}</p>
            </template>
            <p class="muted">{{ t('每个客户端将获得独立的 Client Key。创建后请在结果窗口导出 CSV。') }}</p>
          </template>
          <label v-else-if="mode !== 'credentialNote'">{{ t('名称') }}<input v-model="formName" :placeholder="tab === 'client' ? t('例如 书桌 Kindle') : t('例如 android-release')" maxlength="80" required></label>
          <template v-if="credentialKind === 'upload'">
            <label>{{ t('CI 平台（可选）') }}
              <input v-model="credentialPlatform" type="text" list="credential-ci-platforms" maxlength="80"
                     aria-describedby="credential-ci-platform-hint">
            </label>
            <datalist id="credential-ci-platforms">
              <option value="GitHub Actions"></option>
              <option value="GitLab CI"></option>
              <option value="Jenkins"></option>
              <option value="Azure Pipelines"></option>
              <option value="CircleCI"></option>
              <option value="Buildkite"></option>
            </datalist>
            <p id="credential-ci-platform-hint" class="muted">{{ t('可选择或填写平台名称，最多 40 个字符。平台会显示在发布记录和操作日志的来源栏。') }}</p>
          </template>
          <label>{{ t('用途备注（可选）') }}<textarea v-model="credentialNote" rows="3" maxlength="240"></textarea></label>
          <p v-if="mode === 'credential' || mode === 'batchClients'" class="muted">{{ t('项目 {project} · {scope}', { project: selected?.slug ?? '', scope: t(tab === 'client' ? '检查更新、下载产物和访问本机备份（需启用）' : '仅上传和发布') }) }}</p>
        </template>
        <p v-else-if="mode === 'completeRotation'">{{ t('「{newKey}」已成功上传。确认后会立即撤销旧 Key「{oldKey}」。', { newKey: selectedCredential?.name ?? '', oldKey: selectedCredential?.replacesName ?? '' }) }}</p>
        <template v-else-if="mode === 'revoke'">
          <p>{{ t('撤销「{name}」后，该凭据将立即失效。', { name: selectedCredential?.name ?? '' }) }}</p>
          <p v-if="selectedCredential?.backupCount" class="error">{{ t('设备将无法取回已有备份，新凭据也无法恢复这些备份。') }}</p>
          <p v-if="selectedCredential?.replacementName && !selectedCredential.replacementUsed" class="error">
            {{ t('替换 Key「{name}」还没有成功上传记录。提前撤销可能导致工作流无法发版。', { name: selectedCredential.replacementName }) }}
          </p>
        </template>
        <p v-else-if="mode === 'sign'">{{ t('私钥由服务加密保管。请下载公钥或复制原始公钥，用于构建客户端。') }}</p>
        <template v-else-if="mode === 'revokeSigning'">
          <p>{{ t('撤销后，受影响的在架版本会立即下架。要恢复更新，请用新公钥重新构建客户端并手动安装到设备。') }}</p>
          <p v-if="impactLoading" class="muted" role="status">{{ t('正在查询受影响版本…') }}</p>
          <div v-else-if="signingImpact" class="withdrawal-preview">
            <strong>{{ t('将下架 {count} 个版本', { count: signingImpact.count }) }}</strong>
            <ul v-if="signingImpact.items.length" class="affected-releases">
              <li v-for="item in signingImpact.items" :key="item.tag">{{ t('{tag} · 构建 {build}', { tag: item.tag, build: item.build }) }}</li>
            </ul>
            <div v-if="impactOffset || signingImpact.next !== null" class="actions">
              <button v-if="impactOffset" type="button" class="outline" @click="loadSigningImpact(Math.max(0, impactOffset - 50))">{{ t('上一页') }}</button>
              <button v-if="signingImpact.next !== null" type="button" class="outline" @click="loadSigningImpact(signingImpact.next)">{{ t('下一页') }}</button>
            </div>
          </div>
          <button v-else type="button" class="outline" @click="modalError = ''; loadSigningImpact(0)">{{ t('重试预览') }}</button>
          <label>{{ t('输入项目标识 {project} 确认', { project: selected?.slug ?? '' }) }}
            <input v-model="confirmProject" autocomplete="off" spellcheck="false" maxlength="36" required>
          </label>
        </template>
        <template v-else-if="mode === 'value' && batchKeys.length">
          <p role="status">{{ t('已创建 {count} 个客户端。请在关闭前导出并妥善保管 CSV 文件。', { count: batchKeys.length }) }}</p>
          <p class="muted">{{ t('文件包含客户端名称和明文 Client Key。关闭后无法再次查看或导出。') }}</p>
          <div class="config-list batch-keys">
            <div v-for="client in batchKeys" :key="client.id" class="config-row">
              <div><strong>{{ client.name }}</strong><code>{{ client.key }}</code></div>
              <button type="button" class="outline config-copy" :aria-label="t('复制「{name}」的 Client Key', { name: client.name })"
                      @click="copy(client.key, client.id)">{{ t(copied === client.id ? '已复制' : '复制') }}</button>
            </div>
          </div>
        </template>
        <template v-else-if="mode === 'value'">
          <p>{{ t('凭据只在创建时显示一次。关闭前请复制并妥善保存。') }}</p>
          <p class="muted">{{ credentialHint }}</p>
          <p v-if="isRotation" class="muted">{{ t('更新 CI 中的密钥并运行上传。成功后回到列表刷新，从新 Key 的记录撤销旧 Key。') }}</p>
          <label>{{ tab === 'client' ? 'Client Key' : t('上传密钥') }}<input :value="visibleKey" readonly spellcheck="false"></label>
          <label v-if="kindleClientConfig">{{ t('Kindle 配置') }}<textarea :value="kindleClientConfig" rows="3" readonly spellcheck="false"></textarea></label>
          <div class="actions">
            <button type="button" class="outline" @click="copy(visibleKey, 'key')">{{ copied === 'key' ? t('已复制') : t('复制凭据') }}</button>
            <button v-if="kindleClientConfig" type="button" class="outline" @click="copy(kindleClientConfig, 'config')">{{ copied === 'config' ? t('已复制') : t('复制设备配置') }}</button>
          </div>
        </template>
        <template v-else-if="mode === 'public' && signing">
          <label>{{ t('Ed25519 公钥（PEM）') }}<textarea :value="signing.pem" readonly rows="4" spellcheck="false"></textarea></label>
          <label>{{ t('原始公钥（Base64）') }}<input :value="signing.raw" readonly spellcheck="false"></label>
          <div class="actions">
            <button type="button" class="outline" @click="copy(signing.raw, 'raw')">{{ copied === 'raw' ? t('已复制') : t('复制 Base64') }}</button>
            <button type="button" class="outline" @click="downloadPublicKey">{{ t('下载 PEM') }}</button>
          </div>
        </template>
        <template v-else-if="mode === 'security' && account">
          <div><button type="button" class="outline" @click="openPasswordChange">{{ t('修改密码') }}</button></div>
          <p>{{ t('两步验证') }}<span class="status" :class="account.totp ? 'good' : 'closed'">{{ account.totp ? t('已启用') : t('未启用') }}</span></p>
          <button v-if="!account.totp && !totpSetup" type="button" class="outline" @click="installTotp">{{ t('设置两步验证') }}</button>
          <template v-else>
            <template v-if="totpSetup">
              <p class="muted">{{ t('用验证器扫描二维码，或手动输入设置密钥。') }}</p>
              <img :src="totpSetup.image" :alt="t('两步验证设置二维码')" width="160" height="160">
              <label>{{ t('设置密钥') }}<input :value="totpSetup.secret" readonly></label>
              <div><button type="button" class="outline" @click="copy(totpSetup.secret, 'totp')">{{ copied === 'totp' ? t('已复制') : t('复制设置密钥') }}</button></div>
            </template>
            <label>{{ t('当前密码') }}<input v-model="currentPassword" type="password" autocomplete="current-password" maxlength="256" required></label>
            <label>{{ t('验证器验证码') }}<input v-model="currentCode" inputmode="numeric" autocomplete="one-time-code" pattern="[0-9]{6}" maxlength="6" required></label>
          </template>
        </template>
        <template v-else-if="mode === 'password' && account">
          <p class="muted">{{ t('修改后，其他设备上的登录会退出。') }}</p>
          <label>{{ t('当前密码') }}<input v-model="currentPassword" type="password" autocomplete="current-password" maxlength="256" required></label>
          <label>{{ t('新密码') }}<input v-model="newPassword" type="password" autocomplete="new-password" minlength="14" maxlength="256" required></label>
          <label>{{ t('确认新密码') }}<input v-model="confirmNewPassword" type="password" autocomplete="new-password" minlength="14" maxlength="256" required></label>
          <label v-if="account.totp">{{ t('验证器验证码') }}<input v-model="currentCode" inputmode="numeric" autocomplete="one-time-code" pattern="[0-9]{6}" maxlength="6" required></label>
        </template>
        <p v-if="modalError" class="error" role="alert">{{ feedbackText(modalError) }}</p>
      </fieldset>
      <div class="dialog-actions">
        <button v-if="modalBusy && mode === 'artifact'" type="button" class="quiet" @click="uploadCancellation?.abort(new Error('上传已取消。'))">{{ t('取消上传') }}</button>
        <button v-else type="button" class="quiet" :disabled="modalBusy" @click="close">{{ mode === 'value' || mode === 'public' ? t('完成') : t('关闭') }}</button>
        <button v-if="batchKeys.length" type="button" class="primary" @click="exportClientKeys">{{ t('导出 Client Key（CSV）') }}</button>
        <button v-if="mode !== 'value' && mode !== 'public' && (mode !== 'security' || account?.totp || totpSetup)" class="primary"
                :class="{ danger: mode === 'revoke' || mode === 'revokeSigning' || mode === 'withdraw' || mode === 'deleteDraft' || mode === 'completeRotation' || mode === 'deleteProject' }" :disabled="modalBusy || (mode === 'withdraw' && !preview) ||
                  (projectConfirmationRequired && confirmProject !== selected?.slug) || (mode === 'revokeSigning' && (impactLoading || !signingImpact || confirmProject !== selected?.slug))">
          {{ t(modalBusy ? '处理中…' : ({
            project: '创建项目', verification: '保存设置', tag: '创建草稿', artifact: '上传产物', publish: '确认发布', withdraw: '确认下架', notes: '保存说明', deleteDraft: '确认删除',
            deleteProject: '确认删除', archiveProject: '确认归档', restoreProject: '确认恢复',
            backupSettings: '保存设置',
            batchClients: '批量创建',
            credential: '创建', credentialNote: editingUploadCredential ? '保存设置' : '保存备注', rotate: '创建新 Key', completeRotation: '撤销旧 Key', revoke: '确认撤销', sign: '生成密钥对', revokeSigning: '确认撤销密钥', security: account?.totp ? '关闭两步验证' : '启用两步验证', password: '修改密码',
          })[mode]) }}
        </button>
      </div>
    </form>
  </dialog>
</template>
