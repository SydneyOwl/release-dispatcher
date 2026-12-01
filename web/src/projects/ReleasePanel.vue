<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { APIError, localizeAPIMessage, request } from '../api'
import { t } from '../i18n'
import { date, fileSize } from '../format'
import type { GlobalSettings } from '../settings'
import ReleaseShares from './ReleaseShares.vue'
import GitHubRuns from './GitHubRuns.vue'
import ArtifactAnalysis from './ArtifactAnalysis.vue'
import { checkLabels, platforms, targets, type GitHubArtifact, type Project, type RecentGitHubRuns, type Release, type ReleaseAction, type ReleaseDetail, type ReleaseFilters } from './types'

const props = defineProps<{
  project: Project
  releases: Release[]
  detail: ReleaseDetail | null
  filters: ReleaseFilters
  link: (tag: string) => string
  currentTag?: string
}>()
const canVerify = computed(() => platforms[targets[props.project.target].platform].builtin || Boolean(props.project.artifactScriptSHA256))
const emit = defineEmits<{
  filter: [value: ReleaseFilters]
  action: [action: ReleaseAction]
  back: []
  signing: []
  settings: []
  verified: [slug: string, release: Release]
  loginRequired: [error: APIError]
}>()

const search = ref(props.filters.q)
const copied = ref<'hash' | 'md5' | 'link' | ''>('')
const copyError = ref('')
const sharing = ref<Release>()
const recentGitHubRuns = ref<RecentGitHubRuns>()
const checks = reactive<Record<string, { state: 'running' | 'passed' | 'failed'; message?: string }>>({})
const checkKey = (release: Release) => `${props.project.slug}/${release.tag}/${release.sha256}`
const check = (release: Release) => checks[checkKey(release)]
const artifactPath = (slug: string, tag: string) => `/projects/${slug}/releases/${tag}/artifact`
const downloadURL = (release: Release) => `/api/admin${artifactPath(props.project.slug, release.tag)}`
watch(() => props.filters.q, value => search.value = value)
watch(() => props.detail?.tag, () => { copied.value = ''; copyError.value = '' })
const source = (release: Release) => release.source === 'actions'
  ? release.ciPlatform || (release.githubArtifact ? 'GitHub Actions' : 'CI') : t('网页')
const time = (value?: number | null) => value == null ? '—' : date(value)

function githubPreview(artifact: GitHubArtifact) {
  const recent = recentGitHubRuns.value
  if (recent?.repository !== artifact.repository) return
  return recent.items.find(run => run.id === artifact.runId && run.runAttempt === artifact.attempt)
}

function blockerLabel(blocker: ReleaseDetail['blockers'][number]) {
  if (blocker.code === 'build_too_low') {
    const build = blocker.message.match(/\d+/)?.[0]
    if (build) return t('构建号必须高于已发布过的最高构建号 {build}。', { build })
  }
  return t(blocker.message)
}

function status(release: Release) {
  if (release.withdrawn !== null) return { style: 'closed', label: '已下架' }
  if (release.published !== null) return { style: 'good', label: '在架' }
  return { style: 'pending', label: '草稿' }
}

async function verify(release: Release) {
  const key = checkKey(release)
  if (checks[key]?.state === 'running') return
  const slug = props.project.slug
  checks[key] = { state: 'running' }
  try {
    const scriptBudget = props.project.artifactScriptSHA256 ? (await request<GlobalSettings>('/settings')).values.scriptSeconds * 1000 : 0
    await request(`${artifactPath(slug, release.tag)}/verify`, 'POST', { sha256: release.sha256 }, 60_000 + scriptBudget)
    checks[key] = { state: 'passed' }
    emit('verified', slug, release)
  } catch (error) {
    if (error instanceof APIError && error.code === 'login_required') {
      delete checks[key]
      emit('loginRequired', error)
      return
    }
    checks[key] = {
      state: 'failed',
      message: error instanceof APIError ? error.message : '校验未完成，请重试。',
    }
  }
}

async function copy(value: string, kind: 'hash' | 'md5' | 'link') {
  try {
    await navigator.clipboard.writeText(value)
    copied.value = kind
    copyError.value = ''
  } catch {
    copied.value = ''
    copyError.value = kind === 'link' ? '无法访问剪贴板，可以从浏览器地址栏复制链接。' : '无法访问剪贴板，可以选中产物摘要手动复制。'
  }
}
function copyLink() {
  return copy(window.location.href, 'link')
}
</script>

<template>
  <template v-if="detail">
    <button class="text-button" @click="emit('back')">{{ t('‹ 返回版本列表') }}</button>
    <div class="release-detail-heading">
      <div>
        <div class="actions"><h2 class="version-title">{{ detail.tag }}</h2><span class="status" :class="status(detail).style">{{ currentTag === detail.tag ? t('当前推送') : t(status(detail).label) }}</span></div>
        <p class="muted">{{ t('构建 {build} · {source}', { build: detail.build, source: source(detail) }) }}</p>
      </div>
      <div class="actions">
        <button class="outline" @click="copyLink">{{ copied === 'link' ? t('已复制链接') : t('复制链接') }}</button>
        <template v-if="detail.published === null">
          <button class="outline" @click="emit('action', 'notes')">{{ t('编辑说明') }}</button>
          <button class="outline text-danger" @click="emit('action', 'deleteDraft')">{{ t('删除草稿') }}</button>
        </template>
        <button v-else-if="detail.withdrawn === null" class="outline text-danger" @click="emit('action', 'withdraw')">{{ t('立即下架') }}</button>
      </div>
    </div>
    <p v-if="copyError" class="error error-banner" role="alert">{{ t(copyError) }}</p>
    <ol v-if="detail.published === null" class="release-steps" :aria-label="t('发版步骤')">
      <li data-state="done"><span>✓</span> {{ t('草稿已创建') }}</li>
      <li :data-state="detail.size ? 'done' : 'active'"><span>{{ detail.size ? '✓' : '2' }}</span> {{ t('上传产物') }}</li>
      <li :data-state="detail.blockers.length ? 'waiting' : 'active'"><span>3</span> {{ t('确认发布') }}</li>
    </ol>

    <section v-if="detail.published === null" class="panel panel-body publish-check">
      <div class="stack">
        <h2>{{ t('发布检查') }}</h2>
        <ul v-if="detail.blockers.length" class="blockers">
          <li v-for="blocker in detail.blockers" :key="blocker.code">
            {{ blockerLabel(blocker) }}
            <button v-if="blocker.code === 'signing_required'" class="text-button" @click="emit('signing')">{{ t('打开签名设置') }}</button>
          </li>
        </ul>
        <p v-else class="good-text">{{ t('检查通过，可以发布。') }}</p>
      </div>
      <div class="actions">
        <button class="outline" @click="emit('action', 'artifact')">{{ detail.size ? t('替换产物') : t('上传产物') }}</button>
        <button class="primary" :disabled="detail.blockers.length > 0" @click="emit('action', 'publish')">{{ t('确认发布') }}</button>
      </div>
    </section>

    <div class="release-detail-grid">
      <section class="panel">
        <h2 class="panel-title">{{ t('产物和签名') }}</h2>
        <div class="panel-body stack">
          <dl>
            <dt>{{ t('产物') }}</dt><dd>{{ detail.size ? `${detail.artifactName || t(platforms[targets[project.target].platform].artifact)} · ${fileSize(detail.size)}` : t('待上传') }}</dd>
            <dt>{{ t('产物校验') }}</dt><dd :role="check(detail)?.state === 'passed' ? 'status' : undefined">{{ check(detail)?.state === 'passed' ? t('手动校验通过') : t(checkLabels[detail.check]) }}</dd>
            <dt>{{ t('上传时间') }}</dt><dd>{{ time(detail.uploadedAt) }}</dd>
            <dt>{{ t('签名') }}</dt><dd>{{ detail.published !== null ? t('Ed25519 · 已签名') : t('发布时签名') }}</dd>
            <template v-if="detail.signingFingerprint"><dt>{{ t('公钥指纹') }}</dt><dd><code>{{ detail.signingFingerprint }}</code></dd></template>
            <template v-if="detail.sha256"><dt>SHA-256</dt><dd><code>{{ detail.sha256 }}</code>
              <button type="button" class="quiet config-copy" :aria-label="t('复制 SHA-256')" @click="copy(detail.sha256, 'hash')">{{ copied === 'hash' ? t('已复制') : t('复制') }}</button></dd></template>
            <template v-if="detail.md5"><dt>MD5</dt><dd><code>{{ detail.md5 }}</code>
              <button type="button" class="quiet config-copy" :aria-label="t('复制 MD5')" @click="copy(detail.md5, 'md5')">{{ copied === 'md5' ? t('已复制') : t('复制') }}</button></dd></template>
          </dl>
          <div v-if="detail.size" class="actions">
            <button v-if="canVerify" class="outline" :disabled="check(detail)?.state === 'running'" @click="verify(detail)">
              {{ check(detail)?.state === 'running' ? t('校验中…') : t('校验产物') }}
            </button>
            <a class="outline action-link" :href="downloadURL(detail)" download>{{ t('下载产物') }}</a>
            <button v-if="detail.published !== null" class="outline" @click="sharing = detail">{{ t('分享链接') }}</button>
          </div>
          <p v-if="check(detail)?.state === 'failed'" class="error" role="alert">{{ localizeAPIMessage(check(detail)?.message ?? '') }}</p>
        </div>
      </section>
      <section class="panel">
        <h2 class="panel-title">{{ t('发布详情') }}</h2>
        <div class="panel-body stack">
          <dl>
            <dt>{{ t('创建时间') }}</dt><dd>{{ time(detail.created) }}</dd>
            <dt>{{ t('发布时间') }}</dt><dd>{{ time(detail.published) }}</dd>
            <dt>{{ t('上次下载时间') }}</dt><dd>{{ time(detail.lastDownloadedAt) }}</dd>
            <template v-if="detail.withdrawn !== null">
              <dt>{{ t('下架时间') }}</dt><dd>{{ time(detail.withdrawn) }}</dd>
              <dt>{{ t('下架原因') }}</dt><dd>{{ detail.withdrawalReason || t('未填写') }}</dd>
            </template>
          </dl>
          <GitHubRuns v-if="detail.githubArtifact" :key="`${project.slug}/${detail.tag}`"
                      :slug="project.slug" :release-tag="detail.tag" :artifact="detail.githubArtifact" :label="source(detail)"
                      @login-required="emit('loginRequired', $event)" />
          <div><h3>{{ t('更新说明') }}</h3><p class="release-notes">{{ detail.notes || t('没有填写更新说明。') }}</p></div>
        </div>
      </section>
    </div>
    <ArtifactAnalysis v-if="detail.size" :key="checkKey(detail)" :slug="project.slug" :release="detail"
                      @login-required="emit('loginRequired', $event)" />
  </template>

  <template v-else>
    <form class="filters" role="search" :aria-label="t('筛选版本')" @submit.prevent="emit('filter', { ...filters, q: search.trim() })">
      <label>{{ t('Tag 或构建号') }}<input v-model="search" type="search" maxlength="20" :placeholder="t('例如 v1.2.3')"></label>
      <label>{{ t('状态') }}
        <select :value="filters.status" @change="emit('filter', { ...filters, q: search.trim(), status: ($event.target as HTMLSelectElement).value })">
          <option value="">{{ t('全部状态') }}</option><option value="draft">{{ t('草稿') }}</option><option value="available">{{ t('在架') }}</option><option value="withdrawn">{{ t('已下架') }}</option>
        </select>
      </label>
      <label>{{ t('来源') }}
        <select :value="filters.source" @change="emit('filter', { ...filters, q: search.trim(), source: ($event.target as HTMLSelectElement).value })">
          <option value="">{{ t('全部来源') }}</option><option value="web">{{ t('网页') }}</option><option value="actions">{{ t('CI 发布') }}</option>
        </select>
      </label>
      <label>{{ t('排序') }}
        <select :value="filters.sort" @change="emit('filter', { ...filters, q: search.trim(), sort: ($event.target as HTMLSelectElement).value })">
          <option value="">{{ t('构建号从高到低') }}</option><option value="build-asc">{{ t('构建号从低到高') }}</option><option value="created">{{ t('最新创建优先') }}</option>
        </select>
      </label>
      <button class="outline">{{ t('搜索') }}</button>
      <button v-if="filters.q || filters.status || filters.source || filters.sort" class="quiet" type="button" @click="search = ''; emit('filter', { q: '', status: '', source: '', sort: '' })">{{ t('清除筛选') }}</button>
    </form>

    <section class="panel">
      <h2 class="panel-title">{{ t('发布记录') }}</h2>
      <p v-if="!releases.length" class="panel-body muted">{{ filters.q || filters.status || filters.source ? t('没有匹配的版本，可以调整筛选条件。') : t('还没有版本。新建草稿后即可上传产物。') }}</p>
      <div v-else class="table-wrap">
        <table class="release-table release-list responsive-table" role="table" :aria-label="t('发布记录')">
          <thead role="rowgroup"><tr role="row"><th role="columnheader" scope="col">Tag</th><th role="columnheader" scope="col">{{ t('构建号') }}</th><th role="columnheader" scope="col">{{ t('状态') }}</th><th role="columnheader" scope="col">{{ t('来源') }}</th><th role="columnheader" scope="col">{{ t('产物') }}</th><th role="columnheader" scope="col">{{ t('校验') }}</th><th role="columnheader" scope="col">{{ t('时间') }}</th><th role="columnheader" scope="col">{{ t('操作') }}</th></tr></thead>
          <tbody role="rowgroup"><tr role="row" v-for="release in releases" :key="release.tag">
            <td role="cell"><a class="tag-link" :href="link(release.tag)">{{ release.tag }}</a></td>
            <td role="cell" :data-label="t('构建号')">{{ release.build }}</td>
            <td role="cell"><span class="status" :class="status(release).style">{{ currentTag === release.tag ? t('当前推送') : t(status(release).label) }}</span></td>
            <td role="cell" :data-label="t('来源')">
              <GitHubRuns v-if="release.githubArtifact" :slug="project.slug" :release-tag="release.tag" :artifact="release.githubArtifact" :label="source(release)"
                          :preview="githubPreview(release.githubArtifact)" @login-required="emit('loginRequired', $event)" />
              <template v-else>{{ source(release) }}</template>
            </td>
            <td role="cell" :data-label="t('产物')">{{ release.size ? fileSize(release.size) : '—' }}</td>
            <td role="cell" :data-label="t('校验')">
              <span class="status" :class="release.check === 'verified' ? 'good' : release.check === 'required' ? 'pending' : 'closed'"
                    :role="check(release)?.state === 'passed' ? 'status' : undefined">{{ check(release)?.state === 'passed' ? t('手动校验通过') : t(checkLabels[release.check]) }}</span>
            </td>
            <td role="cell" :data-label="t('时间')" :title="t('创建 {created}\n发布 {published}\n上次下载 {downloaded}', { created: time(release.created), published: time(release.published), downloaded: time(release.lastDownloadedAt) })">
              {{ release.published === null ? t('创建 {date}', { date: time(release.created) }) : t('发布 {date}', { date: time(release.published) }) }}
              <p v-if="release.lastDownloadedAt" class="muted">{{ t('下载 {date}', { date: time(release.lastDownloadedAt) }) }}</p>
            </td>
            <td v-if="release.size" role="cell" class="release-row-actions">
              <div class="actions">
                <button v-if="canVerify" class="outline" :disabled="check(release)?.state === 'running'" @click="verify(release)">
                  {{ check(release)?.state === 'running' ? t('校验中…') : t('校验') }}
                </button>
                <a class="outline action-link" :href="downloadURL(release)" :aria-label="t('下载 {tag} 的产物', { tag: release.tag })" download>{{ t('下载') }}</a>
                <button v-if="release.published !== null" class="outline" :aria-label="t('分享 {tag} 的产物', { tag: release.tag })" @click="sharing = release">{{ t('分享') }}</button>
              </div>
              <p v-if="check(release)?.state === 'failed'" class="error row-check-result" role="alert">{{ localizeAPIMessage(check(release)?.message ?? '') }}</p>
            </td>
            <td v-else role="cell" class="release-row-actions muted">—</td>
          </tr></tbody>
        </table>
      </div>
      <GitHubRuns :key="project.slug" :slug="project.slug" @recent-loaded="recentGitHubRuns = $event"
                  @settings="emit('settings')" @login-required="emit('loginRequired', $event)" />
    </section>
  </template>
  <ReleaseShares v-if="sharing" :project="project.slug" :release="sharing" :archived="Boolean(project.archivedAt)"
                 @close="sharing = undefined" @login-required="emit('loginRequired', $event)" />
</template>
