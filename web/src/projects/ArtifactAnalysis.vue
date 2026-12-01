<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { APIError, request } from '../api'
import { t } from '../i18n'
import { fileSize } from '../format'
import type { ReleaseDetail } from './types'

interface APK {
  package?: string
  label?: string
  versionName?: string
  versionCode?: string
  minSdk?: string
  targetSdk?: string
  abis?: string[]
  permissions?: string[]
  manifestRead: boolean
  signature: 'verified' | 'failed' | 'unavailable'
  certificates?: string[]
}
interface Snapshot {
  tag: string
  build: number
  size: number
  format: 'apk' | 'zip' | 'elf' | 'file'
  entryCount: number
  warning?: string
  groups?: Record<string, number>
  apk?: APK
  elf?: { machine: string; class: string }
}
interface Analysis {
  current: Snapshot
  baseline: Snapshot | null
  compared: boolean
  total: number
  entries: { name: string; before: number | null; after: number | null }[]
}

const props = defineProps<{ slug: string; release: ReleaseDetail }>()
const emit = defineEmits<{ loginRequired: [error: APIError] }>()
const busy = ref(false)
const error = ref('')
const baseTag = ref('')
const result = ref<Analysis>()
const lifetime = new AbortController()
onBeforeUnmount(() => lifetime.abort())

const formats = { apk: 'Android APK', zip: 'ZIP', elf: 'ELF', file: '普通文件' }
const signatures = { verified: '验证通过', failed: '验证未通过或未完成', unavailable: '签名工具不可用' }
const permissionChanges = { added: '+ 新增', removed: '− 移除', kept: '保留' }
const groupLabels = {
  native: '原生库', dex: 'DEX', resources: '资源', assets: 'Assets',
  other: '其他文件', overhead: '签名、对齐及 ZIP 开销',
}

function size(bytes: number | null | undefined) {
  if (bytes == null) return '—'
  return bytes < 1024 ? bytes + ' B' : fileSize(bytes)
}

function delta(bytes: number) {
  if (!bytes) return '0 B'
  return (bytes > 0 ? '+' : '−') + size(Math.abs(bytes))
}

function metadata(snapshot: Snapshot) {
  const { apk, elf } = snapshot
  const fields: Record<string, string> = {
    格式: t(formats[snapshot.format]),
  }
  if (snapshot.format !== 'file') fields.条目数 = String(snapshot.entryCount)
  if (apk) {
    fields['APK 清单'] = apk.manifestRead ? t('已读取') : t('未能读取')
    if (apk.manifestRead) {
      Object.assign(fields, {
        应用名: apk.label,
        包名: apk.package,
        versionName: apk.versionName,
        versionCode: apk.versionCode,
        '最低 SDK': apk.minSdk,
        '目标 SDK': apk.targetSdk,
        ABI: apk.abis?.join(t('、')),
      })
    }
    fields['APK 签名'] = t(signatures[apk.signature])
    fields['证书 SHA-256'] = apk.certificates?.join('\n') ?? ''
  }
  if (elf) fields.架构 = t('{machine} · {bits} 位', { machine: elf.machine, bits: elf.class })
  return fields
}

const metadataRows = computed(() => {
  if (!result.value) return []
  const { current, baseline } = result.value
  const after = metadata(current)
  const before: Record<string, string> = baseline ? metadata(baseline) : {}
  return [...new Set([...Object.keys(after), ...Object.keys(before)])]
    .filter(label => after[label] || before[label])
    .map(label => ({ label, before: before[label], after: after[label] }))
})

const groups = computed(() => {
  if (!result.value?.current.groups) return []
  const { current, baseline } = result.value
  return Object.entries(groupLabels)
    .map(([key, label]) => ({
      label,
      before: baseline?.groups ? baseline.groups[key] ?? 0 : null,
      after: current.groups?.[key] ?? 0,
    }))
    .filter(row => row.before || row.after)
})

const permissions = computed(() => {
  if (!result.value?.current.apk?.manifestRead) return null
  const current = result.value.current.apk.permissions ?? []
  const previous = result.value.baseline?.apk
  if (!previous?.manifestRead) return { current, diff: null }

  const before = new Set(previous.permissions)
  const after = new Set(current)
  const added = current.filter(name => !before.has(name))
  const removed = [...before].filter(name => !after.has(name))
  const kept = current.filter(name => before.has(name))
  return {
    current,
    diff: {
      before: before.size,
      added: added.length,
      removed: removed.length,
      rows: [
        ...added.map(name => ({ name, change: 'added' as const })),
        ...removed.map(name => ({ name, change: 'removed' as const })),
        ...kept.map(name => ({ name, change: 'kept' as const })),
      ],
    },
  }
})

async function analyze() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  result.value = undefined
  const query = new URLSearchParams({ sha256: props.release.sha256, base: baseTag.value })
  try {
    const report = await request<Analysis | undefined>(
      '/projects/' + props.slug + '/releases/' + props.release.tag + '/artifact/analysis?' + query,
      'GET', undefined, 110_000, lifetime.signal,
    )
    if (!report?.current || !Array.isArray(report.entries)) {
      error.value = '服务未返回可显示的产物分析结果，请重试。'
      return
    }
    result.value = report
  } catch (failure) {
    if (lifetime.signal.aborted) return
    if (failure instanceof APIError && failure.code === 'login_required') {
      emit('loginRequired', failure)
    } else {
      error.value = failure instanceof APIError ? failure.message : '分析未完成，请重试。'
    }
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="panel artifact-analysis">
    <h2 class="panel-title">{{ t('产物分析') }}</h2>
    <div class="panel-body stack analysis-content" :aria-busy="busy">
      <form class="analysis-controls" @submit.prevent="analyze">
        <label for="analysis-baseline">{{ t('对比基准 Tag') }}</label>
        <select id="analysis-baseline" v-model="baseTag" :disabled="busy">
          <option value="">{{ t('上一个已发布版本') }}</option>
          <option v-for="tag in release.artifactBaselineTags" :key="tag" :value="tag">{{ tag }}</option>
        </select>
        <button class="outline" :disabled="busy">{{ busy ? t('分析中…') : t('分析产物') }}</button>
      </form>
      <p v-if="busy" class="muted" role="status">{{ t('正在读取产物结构和签名信息…') }}</p>
      <p v-if="error" class="error" role="alert">{{ t(error) }}</p>
      <template v-if="result && !busy">
        <p v-if="result.current.warning" class="muted">{{ result.current.tag }} · {{ t(result.current.warning) }}</p>
        <p v-if="result.baseline?.warning" class="muted">{{ result.baseline.tag }} · {{ t(result.baseline.warning) }}</p>
        <div class="table-wrap">
          <table class="analysis-table" :aria-label="t('产物信息')">
            <thead><tr>
              <th scope="col">{{ t('产物信息') }}</th>
              <th v-if="result.baseline" scope="col">{{ t('{tag} · 构建 {build}', { tag: result.baseline.tag, build: result.baseline.build }) }}</th>
              <th scope="col">{{ t('{tag} · 构建 {build}', { tag: result.current.tag, build: result.current.build }) }}</th>
            </tr></thead>
            <tbody>
              <tr>
                <th scope="row">{{ t('文件大小') }}</th>
                <td v-if="result.baseline">{{ size(result.baseline.size) }}</td>
                <td>
                  <strong>{{ size(result.current.size) }}</strong>
                  <span v-if="result.baseline" class="muted"> · {{ delta(result.current.size - result.baseline.size) }}</span>
                </td>
              </tr>
              <tr v-for="row in metadataRows" :key="row.label">
                <th scope="row">{{ t(row.label) }}</th>
                <td v-if="result.baseline">{{ row.before || '—' }}</td>
                <td>{{ row.after || '—' }}</td>
              </tr>
            </tbody>
          </table>
        </div>

        <details v-if="permissions" class="analysis-disclosure">
          <summary>{{ t('权限') }}
            <span v-if="permissions.diff" class="muted"> · {{ permissions.diff.before }} → {{ t('{count} 项', { count: permissions.current.length }) }} · +{{ permissions.diff.added }} / −{{ permissions.diff.removed }}</span>
            <span v-else class="muted"> · {{ t('{count} 项', { count: permissions.current.length }) }}</span>
          </summary>
          <div v-if="permissions.diff" class="stack analysis-content">
            <p v-if="!permissions.diff.added && !permissions.diff.removed" class="muted">{{ t('权限无变化。') }}</p>
            <div v-if="permissions.diff.rows.length" class="table-wrap">
              <table class="analysis-table permission-table" :aria-label="t('权限差异')">
                <thead><tr><th scope="col">{{ t('权限') }}</th><th scope="col">{{ t('变化') }}</th></tr></thead>
                <tbody><tr v-for="row in permissions.diff.rows" :key="row.name">
                  <th scope="row"><code>{{ row.name }}</code></th>
                  <td :class="{ 'good-text': row.change === 'added', 'text-danger': row.change === 'removed' }">{{ t(permissionChanges[row.change]) }}</td>
                </tr></tbody>
              </table>
            </div>
          </div>
          <ul v-else-if="permissions.current.length" class="permission-list">
            <li v-for="name in permissions.current" :key="name"><code>{{ name }}</code></li>
          </ul>
          <p v-else class="muted">{{ t('未声明权限。') }}</p>
        </details>

        <details v-if="groups.length" class="analysis-disclosure">
          <summary>{{ t('APK 体积构成（压缩后）') }}</summary>
          <div class="table-wrap">
            <table class="analysis-table" :aria-label="t('APK 体积构成')">
              <thead><tr><th scope="col">{{ t('分类') }}</th><th v-if="result.baseline" scope="col">{{ t('基准') }}</th><th scope="col">{{ t('当前') }}</th><th v-if="result.baseline" scope="col">{{ t('变化') }}</th></tr></thead>
              <tbody><tr v-for="row in groups" :key="row.label">
                <th scope="row">{{ t(row.label) }}</th><td v-if="result.baseline">{{ size(row.before) }}</td><td>{{ size(row.after) }}</td><td v-if="result.baseline">{{ row.before == null ? '—' : delta(row.after - row.before) }}</td>
              </tr></tbody>
            </table>
          </div>
        </details>

        <details v-if="result.entries.length || result.compared" class="analysis-disclosure">
          <summary>{{ result.compared ? t('变化最大的条目') : t('体积最大的条目') }}
            <span class="muted"> · {{ result.entries.length ? result.entries.length + ' / ' + result.total : t('无变化') }}</span>
          </summary>
          <div v-if="result.entries.length" class="stack analysis-content">
            <p v-if="result.current.format === 'elf'" class="muted">{{ t('按 ELF 段在文件中的体积比较。') }}</p>
            <div class="table-wrap">
              <table class="analysis-table" :aria-label="t('条目体积')">
                <thead><tr><th scope="col">{{ t('文件路径或段名') }}</th><th v-if="result.compared" scope="col">{{ t('基准') }}</th><th scope="col">{{ t('当前') }}</th><th v-if="result.compared" scope="col">{{ t('变化') }}</th></tr></thead>
                <tbody><tr v-for="(row, index) in result.entries" :key="index">
                  <th scope="row"><code>{{ row.name }}</code></th>
                  <td v-if="result.compared">{{ size(row.before) }}</td>
                  <td>{{ size(row.after) }}</td>
                  <td v-if="result.compared">{{ row.before == null ? t('新增') : row.after == null ? t('移除') : row.before === row.after ? t('同体积变化') : delta(row.after - row.before) }}</td>
                </tr></tbody>
              </table>
            </div>
          </div>
          <p v-else class="muted">{{ result.current.format === 'elf' ? t('ELF 段体积相同。') : t('ZIP 条目的体积和 CRC 相同。') }}</p>
        </details>
      </template>
    </div>
  </section>
</template>

<style scoped>
.artifact-analysis { margin-top: 16px; }
.analysis-content { grid-template-columns: minmax(0, 1fr); justify-items: stretch; }
.analysis-controls { display: grid; grid-template-columns: max-content minmax(0, 240px) max-content; align-items: center; gap: 8px; }
.analysis-controls label, .analysis-controls button { white-space: nowrap; }
.analysis-controls select { min-height: 38px; text-overflow: ellipsis; }
.analysis-table { width: 100%; table-layout: fixed; }
.analysis-table th, .analysis-table td { vertical-align: top; overflow-wrap: anywhere; white-space: pre-line; }
.analysis-table tbody th { background: transparent; }
.analysis-table th:first-child { width: 36%; }
.analysis-disclosure { border-top: 1px solid var(--line); }
.analysis-disclosure > summary { cursor: pointer; font-weight: 620; padding-top: 12px; }
.analysis-disclosure[open] > summary { margin-bottom: 10px; }
.permission-table th:first-child { width: 72%; }
.permission-list { margin: 0; padding-left: 22px; overflow-wrap: anywhere; }
</style>
