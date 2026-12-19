<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref } from 'vue'
import { APIError, request } from '../api'
import { locale, t } from '../i18n'
import type { Backup, BackupHistory, BackupList, Project } from './types'

const props = defineProps<{ project: Project; data: BackupList | BackupHistory; status: string }>()
const emit = defineEmits<{
  device: [id: string]
  filter: [status: string]
  settings: []
  refresh: []
  loginRequired: [error: APIError]
}>()
const list = computed(() => 'totals' in props.data ? props.data : null)
const history = computed(() => 'device' in props.data ? props.data : null)
const totalSize = computed(() => history.value?.items.reduce((sum, item) => sum + item.size, 0) ?? 0)
const dateFormat = computed(() => new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium', timeStyle: 'medium' }))
const date = (value: number) => dateFormat.value.format(value * 1000)
const dialog = ref<HTMLDialogElement>()
const selected = ref<Backup>()
const deleting = ref(false)
const busy = ref(false)
const error = ref('')
const notice = ref('')
const controller = new AbortController()
onUnmounted(() => controller.abort())

function size(bytes: number) {
  if (bytes < 1024) return `${bytes} B`
  return bytes < 1024 * 1024 ? `${(bytes / 1024).toFixed(1)} KiB` : `${(bytes / 1024 / 1024).toFixed(1)} MiB`
}

async function show(item: Backup, remove = false) {
  selected.value = item
  deleting.value = remove
  error.value = notice.value = ''
  await nextTick()
  dialog.value?.showModal()
}

async function perform(item: Backup, remove = false) {
  if (busy.value || !history.value) return
  busy.value = true
  error.value = notice.value = ''
  const path = `/projects/${props.project.slug}/backups/${history.value.device.id}/${item.id}`
  try {
    if (remove) {
      await request(path, 'DELETE')
      dialog.value?.close()
      notice.value = '备份已删除。'
      emit('refresh')
    } else {
      const response = await fetch(`/api/admin${path}/download`, {
        redirect: 'error', signal: AbortSignal.any([controller.signal, AbortSignal.timeout(120_000)]),
      })
      if (!response.ok) throw new APIError(response.status, await response.json().catch(() => undefined))
      const file = await response.blob()
      const digest = await crypto.subtle.digest('SHA-256', await file.arrayBuffer())
      const sha256 = Array.from(new Uint8Array(digest), byte => byte.toString(16).padStart(2, '0')).join('')
      if (file.size !== item.size || sha256 !== item.sha256) {
        error.value = '备份校验失败，未保存文件。'
        return
      }
      if (controller.signal.aborted) return
      const link = document.createElement('a')
      link.href = URL.createObjectURL(file)
      link.download = item.filename
      link.click()
      setTimeout(() => URL.revokeObjectURL(link.href), 1000)
      dialog.value?.close()
    }
  } catch (err) {
    if (err instanceof APIError && err.code === 'login_required') emit('loginRequired', err)
    else error.value = err instanceof APIError ? err.localizedMessage() : '操作未完成，请重试。'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div v-if="history" class="content-heading backup-back">
    <button class="text-button" @click="emit('device', '')"><span aria-hidden="true">←</span> {{ t('返回设备列表') }}</button>
    <span class="muted">{{ t('备份历史') }}</span>
  </div>
  <section class="panel backup-panel">
    <header v-if="list" class="panel-title content-heading">
      <div>
        <div class="actions">
          <h2>{{ t('设备备份') }}</h2>
          <span class="status backup-state" :class="project.backups.enabled ? 'good' : 'closed'">{{ t(project.backups.enabled ? '已开启' : '已关闭') }}</span>
        </div>
        <p class="muted">
          {{ t('{with} / {total} 台设备有备份', { with: list.totals.withBackups, total: list.totals.devices }) }}
          · {{ t('共 {count} 份', { count: list.totals.count }) }} · {{ size(list.totals.size) }}
        </p>
      </div>
      <div class="actions">
        <select :aria-label="t('筛选设备')" class="status-filter" :value="status" @change="emit('filter', ($event.target as HTMLSelectElement).value)">
          <option value="">{{ t('全部设备') }}</option>
          <option value="with">{{ t('已有备份') }}</option>
          <option value="empty">{{ t('暂无备份') }}</option>
          <option value="revoked">{{ t('凭据已撤销') }}</option>
        </select>
        <button class="outline" @click="emit('refresh')">{{ t('刷新') }}</button>
        <button :class="project.backups.enabled ? 'outline' : 'primary'" @click="emit('settings')">
          <svg aria-hidden="true" viewBox="0 0 20 20" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.5">
            <path d="M1 5h2m5 0h11M1 15h11m5 0h2"/><circle cx="5.5" cy="5" r="2.5"/><circle cx="14.5" cy="15" r="2.5"/>
          </svg>
          {{ t('备份设置') }}
        </button>
      </div>
    </header>
    <header v-else-if="history" class="panel-title content-heading">
      <div>
        <div class="actions">
          <h2>{{ history.device.name }}</h2>
          <span v-if="history.device.revoked" class="status closed">{{ t('凭据已撤销') }}</span>
        </div>
        <p class="muted"><code>{{ history.device.id }}</code></p>
      </div>
      <div class="actions">
        <span class="muted">{{ t('共 {count} 份', { count: history.items.length }) }} · {{ size(totalSize) }}</span>
        <button class="outline" :disabled="busy" @click="emit('refresh')">{{ t('刷新') }}</button>
      </div>
    </header>
    <p class="backup-key-rule">{{ t('一设备一 Key。多台设备共用同一个 Client Key 时，会共用备份历史。') }}</p>
    <p v-if="project.archivedAt" class="backup-hint">{{ t('项目已归档，设备无法上传或恢复。管理员仍可管理已有备份。') }}</p>
    <p v-else-if="!project.backups.enabled" class="backup-hint">{{ t('设备备份已关闭。启用后，设备可使用各自的 Client Key 上传和恢复备份。') }}</p>
    <p v-else-if="history?.device.revoked" class="backup-hint">{{ t('原 Client Key 已撤销，设备无法再恢复。管理员仍可下载或删除这些备份。') }}</p>
    <p v-if="notice" class="panel-body notice" role="status">{{ t(notice) }}</p>
    <p v-if="error && !selected" class="panel-body error" role="alert">{{ t(error) }}</p>

    <template v-if="list">
      <p v-if="!list.items.length" class="panel-body muted">{{ t(status ? '没有符合条件的设备。' : '请先在「客户端」为设备创建独立的 Client Key。') }}</p>
      <div v-else class="table-wrap">
        <table class="management-table responsive-table backup-list" role="table" :aria-label="t('设备备份')">
          <thead role="rowgroup"><tr role="row">
            <th v-for="label in ['设备名称', '最近备份时间', '软件版本', '备份数量', '占用空间', '操作']" :key="label" scope="col" role="columnheader">{{ t(label) }}</th>
          </tr></thead>
          <tbody role="rowgroup">
            <tr v-for="device in list.items" :key="device.id" role="row">
              <td role="cell">
                <div class="backup-device">
                  <span class="device-icon" :class="{ inactive: !device.count || device.revoked }" aria-hidden="true">
                    <svg viewBox="0 0 20 20" width="18" height="18" fill="none" stroke="currentColor" stroke-width="1.4">
                      <rect x="4" y="2" width="12" height="16" rx="2"/><path d="M9 15h2"/>
                    </svg>
                  </span>
                  <div>
                    <div class="actions"><strong>{{ device.name }}</strong><span v-if="device.revoked" class="status closed">{{ t('已撤销') }}</span></div>
                    <code :title="device.id">ID · {{ device.id.slice(0, 8) }}</code>
                  </div>
                </div>
              </td>
              <td role="cell" :data-label="t('最近备份时间')">{{ device.latest ? date(device.latest) : t('暂无备份') }}</td>
              <td role="cell" :data-label="t('软件版本')">{{ device.softwareVersion || '—' }}</td>
              <td role="cell" :data-label="t('备份数量')">{{ t('{count} 份', { count: device.count }) }}</td>
              <td role="cell" :data-label="t('占用空间')">{{ device.count ? size(device.size) : '—' }}</td>
              <td role="cell"><button class="text-button" @click="emit('device', device.id)">{{ t('查看历史') }} <span aria-hidden="true">›</span></button></td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>
    <template v-else-if="history">
      <p v-if="!history.items.length" class="panel-body muted">{{ t('暂无备份。只有设备主动上传的备份才会出现在这里。') }}</p>
      <div v-else class="table-wrap">
        <table class="management-table responsive-table backup-list" role="table" :aria-label="t('备份历史')">
          <thead role="rowgroup"><tr role="row">
            <th v-for="label in ['备份时间', '软件版本', '大小', '备注', '操作']" :key="label" scope="col" role="columnheader">{{ t(label) }}</th>
          </tr></thead>
          <tbody role="rowgroup">
            <tr v-for="(item, index) in history.items" :key="item.id" role="row">
              <td role="cell">
                <div class="actions">{{ date(item.created) }} <span v-if="index === 0" class="status good">{{ t('最新') }}</span></div>
                <p class="muted">{{ item.filename }}</p>
              </td>
              <td role="cell" :data-label="t('软件版本')">{{ item.softwareVersion || '—' }}</td>
              <td role="cell" :data-label="t('大小')">{{ size(item.size) }}</td>
              <td role="cell" :data-label="t('备注')">{{ item.note || '—' }}</td>
              <td role="cell"><div class="actions row-actions">
                <button class="text-button" :disabled="busy" @click="show(item)">{{ t('详情') }}</button>
                <button class="text-button" :disabled="busy" @click="perform(item)">{{ t('下载') }}</button>
                <button class="text-button text-danger" :disabled="busy" @click="show(item, true)">{{ t('删除') }}</button>
              </div></td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>
    <footer class="panel-body content-heading muted">
      <span class="actions">
        <svg aria-hidden="true" viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round">
          <path d="M12 3 4 6v6q0 6 8 10 8-4 8-10V6Z"/><path d="m8 12 3 3 5-6"/>
        </svg>
        AES-GCM {{ t('加密存储') }}
      </span>
      <span v-if="list">{{ t('单份上限 {limit} MiB · 每台设备最多 {keep} 份', { limit: project.backups.limitMiB, keep: project.backups.keep }) }}</span>
      <span v-else>{{ t('恢复由设备使用原 Client Key 发起。') }}</span>
    </footer>
  </section>

  <dialog ref="dialog" aria-labelledby="backup-dialog-title" @cancel="busy && $event.preventDefault()" @close="selected = undefined; error = ''">
    <template v-if="selected && history">
      <div class="dialog-head">
        <h2 id="backup-dialog-title">{{ t(deleting ? '删除这份备份？' : '备份详情') }}</h2>
        <button class="quiet" :aria-label="t('关闭')" :disabled="busy" @click="dialog?.close()">×</button>
      </div>
      <div class="dialog-form">
        <template v-if="deleting">
          <p>{{ t('将永久删除「{name}」于 {time} 上传的备份。设备本地配置保持不变。', { name: history.device.name, time: date(selected.created) }) }}</p>
          <code>{{ selected.filename }} · {{ selected.id }}</code>
          <p v-if="history.items.length === 1" class="error">{{ t('这是该设备的最后一份备份。删除后将没有可恢复的记录。') }}</p>
          <p v-else-if="history.items[0].id === selected.id" class="muted">{{ t('删除后，{time} 的备份将成为最新版本。', { time: date(history.items[1].created) }) }}</p>
        </template>
        <dl v-else>
          <dt>{{ t('设备名称') }}</dt><dd>{{ history.device.name }}</dd>
          <dt>{{ t('备份编号') }}</dt><dd><code>{{ selected.id }}</code></dd>
          <dt>{{ t('备份时间') }}</dt><dd>{{ date(selected.created) }}</dd>
          <dt>{{ t('软件版本') }}</dt><dd>{{ selected.softwareVersion || '—' }}</dd>
          <dt>{{ t('文件名') }}</dt><dd>{{ selected.filename }}</dd>
          <dt>{{ t('文件类型') }}</dt><dd>{{ selected.contentType }}</dd>
          <dt>{{ t('配置版本') }}</dt><dd>{{ selected.configVersion || '—' }}</dd>
          <dt>{{ t('文件大小') }}</dt><dd>{{ selected.size }} B</dd>
          <dt>{{ t('备注') }}</dt><dd>{{ selected.note || '—' }}</dd>
          <dt>SHA-256</dt><dd><code>{{ selected.sha256 }}</code></dd>
        </dl>
        <p v-if="error" class="error" role="alert">{{ t(error) }}</p>
      </div>
      <div class="dialog-actions">
        <button class="quiet" :disabled="busy" @click="dialog?.close()">{{ t(deleting ? '取消' : '关闭') }}</button>
        <button class="primary" :class="{ danger: deleting }" :disabled="busy" @click="perform(selected, deleting)">{{ t(busy ? '处理中…' : deleting ? '确认删除' : '下载备份') }}</button>
      </div>
    </template>
  </dialog>
</template>

<style scoped>
.backup-back { margin-bottom: 10px; }
.backup-state::before { content: ""; display: inline-block; width: 6px; height: 6px; margin-right: 5px; vertical-align: 2px; border-radius: 50%; background: currentColor; }
.backup-panel footer { border-top: 1px solid var(--line); padding: 12px 18px; background: var(--rail); }
.backup-key-rule { padding: 12px 18px; background: var(--soft); color: var(--link); font-size: 13px; }
.backup-hint { padding: 12px 18px; background: var(--pending-bg); color: var(--pending); font-size: 13px; }
.backup-panel .notice { margin: 0; }
.backup-device { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: 9px; align-items: center; }
.backup-device code { font-size: 11px; color: var(--muted); }
.device-icon { display: grid; place-items: center; width: 32px; height: 32px; border-radius: 8px; color: var(--link); background: var(--soft); }
.device-icon.inactive { color: var(--muted); background: var(--subtle); border: 1px solid var(--line); }
.backup-list td { vertical-align: middle; }
.backup-list td:first-child { width: 28%; }
.backup-list td:last-child { white-space: nowrap; }
.backup-list .row-actions { flex-wrap: nowrap; }
.dialog-form p { overflow-wrap: anywhere; }
@container (min-width: 781px) {
  .backup-list th:last-child, .backup-list td:last-child { text-align: right; }
  .backup-list .row-actions { justify-content: flex-end; gap: 14px; }
}
@container (max-width: 780px) {
  .backup-list td:first-child, .backup-list td:last-child { grid-column: 1 / -1; width: auto; }
  .backup-list .row-actions { flex-wrap: wrap; gap: 16px; }
}
</style>
