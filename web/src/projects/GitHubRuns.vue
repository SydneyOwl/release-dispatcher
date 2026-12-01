<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { APIError, request } from '../api'
import { t } from '../i18n'
import { date } from '../format'
import type { GitHubArtifact, GitHubRun, RecentGitHubRuns } from './types'

const props = defineProps<{ slug: string; artifact?: GitHubArtifact; releaseTag?: string; preview?: GitHubRun; label?: string }>()
const emit = defineEmits<{ settings: []; recentLoaded: [runs: RecentGitHubRuns]; loginRequired: [error: APIError] }>()
const recent = ref<RecentGitHubRuns>()
const run = ref<GitHubRun>()
const expanded = ref(false)
const error = ref('')
const busy = ref(false)
const repository = computed(() => props.artifact?.repository ?? recent.value?.repository)
const displayRun = computed(() => expanded.value ? run.value ?? props.preview : props.preview ?? run.value)
const unlinkedRuns = computed(() => recent.value?.items.filter(item => !item.linked) ?? [])
const lastActive = computed(() => props.artifact
  ? expanded.value && run.value && active(run.value)
  : recent.value?.items.some(active))
let timer: ReturnType<typeof setTimeout> | undefined
let mounted = true

const activeLabels: Record<string, string> = {
  queued: '排队中', requested: '排队中', pending: '排队中', waiting: '等待中',
  in_progress: '运行中', action_required: '等待操作',
}
const conclusions: Record<string, { label: string; style: string }> = {
  success: { label: '成功', style: 'good' },
  failure: { label: '失败', style: 'failed' },
  timed_out: { label: '超时', style: 'failed' },
  startup_failure: { label: '启动失败', style: 'failed' },
  cancelled: { label: '已取消', style: 'closed' },
  skipped: { label: '已跳过', style: 'closed' },
  neutral: { label: '已完成', style: 'closed' },
  stale: { label: '已过期', style: 'closed' },
  action_required: { label: '需要操作', style: 'pending' },
}

function active(item: GitHubRun) {
  return Object.hasOwn(activeLabels, item.status)
}

function status(item: GitHubRun) {
  if (active(item)) return { label: activeLabels[item.status], style: 'pending' }
  if (Object.hasOwn(conclusions, item.conclusion)) return conclusions[item.conclusion]
  return { label: item.status === 'completed' ? '已结束' : '未知', style: 'closed' }
}

function runURL(id: string, attempt: number) {
  return `https://github.com/${repository.value}/actions/runs/${id}/attempts/${attempt}`
}

async function load() {
  if (busy.value) return
  clearTimeout(timer)
  busy.value = true
  error.value = ''
  const path = `/projects/${props.slug}`
  try {
    if (props.artifact) {
      run.value = await request<GitHubRun | undefined>(`${path}/releases/${props.releaseTag}/github`)
    } else {
      const runs = await request<RecentGitHubRuns>(`${path}/github/runs`)
      if (mounted) {
        recent.value = runs
        emit('recentLoaded', runs)
      }
    }
  } catch (cause) {
    if (!mounted) return
    if (cause instanceof APIError && cause.code === 'login_required') emit('loginRequired', cause)
    else error.value = cause instanceof Error ? cause.message : '无法获取 GitHub Actions 状态。'
  } finally {
    busy.value = false
    if (mounted && lastActive.value) timer = setTimeout(load, 30_000)
  }
}

function toggleRun(event: Event) {
  expanded.value = (event.currentTarget as HTMLDetailsElement).open
  if (expanded.value) void load()
  else clearTimeout(timer)
}

onMounted(() => { if (!props.artifact) void load() })
onUnmounted(() => { mounted = false; clearTimeout(timer) })
</script>

<template>
  <details v-if="artifact" class="github-release" @toggle="toggleRun">
    <summary>
      {{ label ?? 'GitHub Actions' }}
      <span v-if="displayRun" class="status" :class="status(displayRun).style">{{ t(status(displayRun).label) }}</span>
    </summary>
    <div class="github-release-content">
      <a :href="runURL(artifact.runId, artifact.attempt)" target="_blank" rel="noopener noreferrer">{{ t('查看第 {attempt} 次运行', { attempt: artifact.attempt }) }} ↗</a>
      <a :href="`https://github.com/${artifact.repository}/commit/${artifact.sha}`" target="_blank" rel="noopener noreferrer">{{ t('提交') }} <code>{{ artifact.sha.slice(0, 12) }}</code></a>
      <p v-if="busy && !displayRun" class="muted" role="status">{{ t('正在读取构建状态…') }}</p>
      <p v-if="error" role="alert" class="error">{{ t(error) }} <button type="button" class="text-button" @click="load">{{ t('重试') }}</button></p>
    </div>
  </details>
  <details v-else class="github-unlinked">
    <summary>{{ unlinkedRuns.length ? t('未关联发布的构建（{count}）', { count: unlinkedRuns.length }) : t('未关联发布的构建') }}</summary>
    <div class="github-unlinked-content">
      <div class="content-heading">
        <code v-if="repository">{{ repository }}</code>
        <button v-if="recent && !recent.configured" type="button" class="outline" @click="emit('settings')">{{ t('绑定 GitHub Actions') }}</button>
        <button v-else type="button" class="outline" :disabled="busy" @click="load">{{ busy ? t('刷新中…') : t('刷新构建状态') }}</button>
      </div>
      <p v-if="error" class="error" role="alert">{{ t(error) }} <button type="button" class="text-button" @click="emit('settings')">{{ t('打开项目设置') }}</button></p>
      <p v-else-if="recent?.configured && !unlinkedRuns.length" class="muted">{{ t('最近没有未关联的构建。') }}</p>
      <ul v-if="unlinkedRuns.length" class="github-runs-list">
        <li v-for="item in unlinkedRuns" :key="`${item.id}/${item.runAttempt}`" class="github-run">
          <a :href="runURL(item.id, item.runAttempt)" target="_blank" rel="noopener noreferrer">
            <code>{{ item.ref || `#${item.runNumber}` }}</code> <span aria-hidden="true">↗</span>
          </a>
          <span class="status" :class="status(item).style">{{ t(status(item).label) }}</span>
          <time class="muted" :datetime="item.createdAt">{{ date(Date.parse(item.createdAt) / 1000) }}</time>
        </li>
      </ul>
    </div>
  </details>
</template>
