<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import { APIError, request } from '../api'
import { t } from '../i18n'
import { date } from '../format'
import type { Page, Release } from './types'

interface Share {
  id: string
  created: number
  expires: number | null
  protected: boolean
  status: 'active' | 'expired' | 'revoked' | 'unavailable'
  url?: string
}

const props = defineProps<{ project: string; release: Release; archived: boolean }>()
const emit = defineEmits<{ close: []; loginRequired: [error: APIError] }>()
const dialog = ref<HTMLDialogElement>()
const linkPreview = ref<HTMLElement>()
const linkValue = ref<HTMLElement>()
const items = ref<Share[]>([])
const selected = ref<Share>()
const busy = ref(false)
const error = ref('')
const copyState = ref<'copied' | 'manual' | ''>('')
const offset = ref(0)
const nextOffset = ref<number | null>(null)
const expires = ref('')
const code = ref('')
const revokeID = ref('')
const canCreate = computed(() => !props.archived && props.release.published !== null && props.release.withdrawn === null && props.release.size > 0)
const path = computed(() => `/projects/${props.project}/releases/${props.release.tag}/shares`)
const pausedByArchive = computed(() => props.archived && props.release.withdrawn === null)
const states = computed(() => ({ active: '有效', expired: '已过期', revoked: '已撤销', unavailable: pausedByArchive.value ? '项目已归档' : '版本已下架' }))

async function perform(work: () => Promise<void>) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await work()
  } catch (err) {
    if (err instanceof APIError && err.code === 'login_required') emit('loginRequired', err)
    else error.value = err instanceof Error ? err.message : '操作未完成，请重试。'
  } finally {
    busy.value = false
  }
}

function load(page: number) {
  return perform(async () => {
    const result = await request<Page<Share>>(`${path.value}?offset=${page}`)
    items.value = result.items
    offset.value = page
    nextOffset.value = result.next
  })
}

function reveal(share: Share) {
  selected.value = share
  copyState.value = ''
  void nextTick(() => linkPreview.value?.scrollIntoView({ block: 'nearest' }))
}

async function create() {
  const expiry = expires.value ? Math.floor(new Date(expires.value).getTime() / 1000) : null
  if (expiry !== null && (!Number.isFinite(expiry) || expiry * 1000 <= Date.now())) {
    error.value = '请选择将来的到期时间。'
    return
  }
  await perform(async () => {
    const share = await request<Share>(path.value, 'POST', { expires: expiry, code: code.value.trim() })
    reveal(share)
    expires.value = ''
    code.value = ''
  })
  if (selected.value && !error.value) await load(0)
}

function revoke(share: Share) {
  return perform(async () => {
    await request(`${path.value}/${share.id}`, 'DELETE')
    revokeID.value = ''
    if (selected.value?.id === share.id) selected.value = undefined
    items.value = items.value.map(item => item.id === share.id ? { ...item, status: 'revoked', url: undefined } : item)
  })
}

async function copyLink() {
  if (!selected.value?.url) return
  try {
    await navigator.clipboard.writeText(selected.value.url)
    copyState.value = 'copied'
  } catch {
    if (linkValue.value) {
      linkValue.value.focus()
      window.getSelection()?.selectAllChildren(linkValue.value)
    }
    copyState.value = 'manual'
  }
}

onMounted(() => {
  dialog.value?.showModal()
  void load(0)
})
</script>

<template>
  <dialog ref="dialog" class="share-dialog" aria-labelledby="release-share-title"
          @close="emit('close')" @cancel="busy && $event.preventDefault()">
    <div class="dialog-head">
      <h2 id="release-share-title">{{ t('分享 {tag}', { tag: release.tag }) }}</h2>
      <button type="button" class="quiet" :aria-label="t('关闭')" :disabled="busy" @click="dialog?.close()">×</button>
    </div>
    <form v-if="canCreate" @submit.prevent="create">
      <fieldset class="dialog-form" :disabled="busy">
        <p class="muted">{{ t('收件人打开链接即可下载。版本下架后，分享链接会失效。') }}</p>
        <label>{{ t('到期时间（可选，本地时间）') }}
          <input v-model="expires" type="datetime-local">
          <span class="muted">{{ t('留空表示长期有效。') }}</span>
        </label>
        <label>{{ t('提取码（可选）') }}
          <input v-model="code" type="password" autocomplete="new-password" pattern="[A-Za-z0-9]{6,32}"
                 maxlength="32" :placeholder="t('6–32 位英文字母或数字')">
        </label>
        <div class="actions"><button class="primary" type="submit">{{ t('生成分享链接') }}</button></div>
      </fieldset>
    </form>
    <section class="share-list dialog-form" :aria-label="t('分享链接记录')">
      <div v-if="selected?.url" ref="linkPreview" class="share-link-preview">
        <h3>{{ t('分享链接') }}</h3>
        <div class="share-link-row">
          <code ref="linkValue" class="share-link-value" tabindex="0" :aria-label="t('分享链接')">{{ selected.url }}</code>
          <button type="button" class="outline share-copy" @click="copyLink">
            <span aria-live="polite">{{ copyState === 'copied' ? t('已复制') : t('复制链接') }}</span>
          </button>
        </div>
        <p v-if="copyState === 'manual'" class="muted" role="status">{{ t('已选中链接，可手动复制。') }}</p>
        <p v-if="selected.protected" class="muted">{{ t('请将提取码单独发给收件人。') }}</p>
      </div>
      <div class="actions share-list-heading">
        <h2>{{ t('已有链接') }}</h2>
        <button type="button" class="quiet" :disabled="busy" @click="load(offset)">{{ t('刷新') }}</button>
      </div>
      <p v-if="error" class="error" role="alert">{{ t(error) }}</p>
      <p v-if="busy" class="muted" role="status">{{ t('处理中…') }}</p>
      <p v-else-if="!error && !items.length" class="muted">{{ t('还没有分享链接。') }}</p>
      <ul v-if="items.length" class="share-items">
        <li v-for="share in items" :key="share.id">
          <div class="share-item-meta">
            <div class="share-item-state">
              <span class="status" :class="share.status === 'active' ? 'good' : 'closed'">{{ t(states[share.status]) }}</span>
              <span>{{ share.protected ? t('有提取码') : t('无需提取码') }}</span>
            </div>
            <div class="share-item-dates muted">
              <span>{{ t('创建于 {date}', { date: date(share.created) }) }}</span>
              <span>{{ share.expires === null ? t('长期有效') : t('到期于 {date}', { date: date(share.expires) }) }}</span>
            </div>
          </div>
          <div v-if="revokeID === share.id" class="actions">
            <button class="quiet" :disabled="busy" @click="revokeID = ''">{{ t('取消') }}</button>
            <button class="primary danger" :disabled="busy" @click="revoke(share)">{{ t('确认撤销') }}</button>
          </div>
          <div v-else-if="share.status === 'active' || (pausedByArchive && share.status === 'unavailable')" class="actions">
            <button v-if="share.url" class="outline" :disabled="busy" @click="reveal(share)">{{ t('查看链接') }}</button>
            <button class="outline text-danger" :disabled="busy" @click="revokeID = share.id">{{ t('撤销') }}</button>
          </div>
        </li>
      </ul>
      <nav v-if="offset || nextOffset !== null" class="actions" :aria-label="t('分享记录分页')">
        <button v-if="offset" class="outline" :disabled="busy" @click="load(Math.max(0, offset - 50))">{{ t('上一页') }}</button>
        <button v-if="nextOffset !== null" class="outline" :disabled="busy" @click="load(nextOffset)">{{ t('下一页') }}</button>
      </nav>
    </section>
  </dialog>
</template>

<style scoped>
.share-dialog { width: min(560px, calc(100% - 28px)); }
.share-dialog .dialog-head { position: sticky; top: 0; z-index: 1; background: var(--paper); }
.share-list { border-top: 1px solid var(--line); }
.share-link-preview {
  display: grid;
  gap: 8px;
  min-width: 0;
  padding: 12px;
  border: 1px solid var(--line);
  border-radius: 9px;
  background: var(--subtle);
  scroll-margin-block-start: 66px;
}
.share-link-preview h3 { margin: 0; font-size: 13px; font-weight: 650; }
.share-link-row { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: start; gap: 8px; }
.share-link-value {
  min-width: 0;
  padding: 8px 10px;
  border: 1px solid var(--line);
  border-radius: 8px;
  background: var(--bg);
  overflow-wrap: anywhere;
  user-select: all;
}
.share-copy { min-width: 88px; white-space: nowrap; }
.share-list-heading { justify-content: space-between; }
.share-items { margin: 0; padding: 0; list-style: none; }
.share-items li {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: center;
  gap: 12px;
  padding: 12px 0;
  border-top: 1px solid var(--line);
}
.share-item-meta { display: grid; gap: 5px; font-size: 12px; }
.share-item-state, .share-item-dates { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 10px; }
.share-item-dates { font-size: inherit; }
@media (max-width: 480px) {
  .share-link-row, .share-items li { grid-template-columns: minmax(0, 1fr); }
  .share-copy { justify-self: end; }
}
</style>
