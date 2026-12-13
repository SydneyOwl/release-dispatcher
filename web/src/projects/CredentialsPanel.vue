<script setup lang="ts">
import { t } from '../i18n'
import { date } from '../format'
import type { Credential, CredentialAction } from './types'

defineProps<{
  kind: 'client' | 'upload'
  credentials: Credential[]
  status: string
  hiding: string
  error: string
}>()
const emit = defineEmits<{
  filter: [status: string]
  refresh: []
  action: [action: CredentialAction, credential: Credential]
  hide: [credential: Credential]
  backups: [id: string]
}>()
</script>

<template>
  <section class="panel">
    <div class="panel-title section-heading">
      <h2>{{ t(kind === 'client' ? '设备凭据' : 'CI 上传密钥') }}</h2>
      <div class="actions">
        <select :aria-label="t('凭据状态')" class="status-filter" :value="status" @change="emit('filter', ($event.target as HTMLSelectElement).value)">
          <option value="">{{ t('全部状态') }}</option><option value="active">{{ t('启用') }}</option><option value="revoked">{{ t('已撤销') }}</option>
        </select>
        <button class="outline" @click="emit('refresh')">{{ t('刷新') }}</button>
      </div>
    </div>
    <p class="panel-body muted">
      <template v-if="kind === 'client'">{{ t('每台设备使用独立的 Client Key。新凭据无法读取原凭据的备份。') }} </template>
      {{ kind === 'client' ? t('最近检查包含服务没有可用更新的情况。频繁检查的时间最多每分钟记录一次。') : t('轮换时先更新 CI 中的密钥，确认新 Key 上传成功后，再从新 Key 的记录撤销旧 Key。') }}
    </p>
    <p v-if="error" class="panel-body error" role="alert">{{ error }}</p>
    <p v-if="!credentials.length" class="panel-body muted">{{ status ? t('没有符合此状态的凭据。') : t('还没有凭据。') }}</p>
    <div v-else class="table-wrap">
      <table class="management-table credential-list responsive-table" role="table" :aria-label="t('项目凭据')">
        <thead role="rowgroup"><tr role="row"><th role="columnheader" scope="col">{{ t('名称和备注') }}</th><th role="columnheader" scope="col">{{ t('状态') }}</th><th role="columnheader" scope="col">{{ t('创建时间') }}</th>
          <th role="columnheader" scope="col">{{ kind === 'client' ? t('最近成功检查') : t('最近成功上传') }}</th><th role="columnheader" scope="col">{{ t('撤销时间') }}</th><th role="columnheader" scope="col">{{ t('操作') }}</th></tr></thead>
        <tbody role="rowgroup">
          <tr role="row" v-for="credential in credentials" :key="credential.id">
            <td role="cell">
              <strong>{{ credential.name }}</strong>
              <p v-if="kind === 'client'"><button class="text-button" @click="emit('backups', credential.id)">{{ t('查看备份（{count}）', { count: credential.backupCount ?? 0 }) }}</button></p>
              <p v-if="kind === 'upload'" class="muted">{{ credential.ciPlatform || t('未指定 CI 平台') }}</p>
              <p v-if="credential.note" class="muted credential-note">{{ credential.note }}</p>
              <p v-if="credential.replacesName" class="muted">{{ t('替换 {name}', { name: credential.replacesName }) }}</p>
              <p v-if="credential.replacementName" class="muted">{{ t('正在由 {name} 替换', { name: credential.replacementName }) }}</p>
            </td>
            <td role="cell">
              <span class="status" :class="credential.revoked ? 'closed' : 'good'">{{ credential.revoked ? t('已撤销') : t('启用') }}</span>
              <p v-if="credential.rotationPending" class="muted">{{ credential.lastUsed ? t('可完成轮换') : t('等待首次成功上传') }}</p>
            </td>
            <td role="cell" :data-label="t('创建时间')">{{ date(credential.created) }}</td>
            <td role="cell" :data-label="kind === 'client' ? t('最近成功检查') : t('最近成功上传')">{{ credential.lastUsed === null ? t('暂无记录') : date(credential.lastUsed) }}</td>
            <td role="cell" :data-label="t('撤销时间')">{{ credential.revoked === null ? '—' : date(credential.revoked) }}</td>
            <td role="cell">
              <div class="actions row-actions">
                <button class="text-button" @click="emit('action', 'credentialNote', credential)">{{ t(kind === 'client' ? '备注' : '编辑') }}</button>
                <template v-if="credential.revoked === null">
                  <button v-if="credential.rotationPending" class="text-button" :disabled="credential.lastUsed === null" @click="emit('action', 'completeRotation', credential)">{{ t('撤销旧 Key') }}</button>
                  <button v-else-if="kind === 'upload' && !credential.replacementName" class="text-button" @click="emit('action', 'rotate', credential)">{{ t('轮换') }}</button>
                  <button class="text-button text-danger" @click="emit('action', 'revoke', credential)">{{ credential.rotationPending ? t('撤销新 Key') : t('撤销') }}</button>
                </template>
                <button v-else type="button" class="text-button text-danger" :disabled="Boolean(hiding)"
                        @click="emit('hide', credential)">{{ hiding === credential.id ? t('删除中…') : t('删除') }}</button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>
