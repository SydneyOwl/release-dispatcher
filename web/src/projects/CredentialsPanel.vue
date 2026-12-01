<script setup lang="ts">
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
}>()
</script>

<template>
  <section class="panel">
    <div class="panel-title section-heading">
      <h2>{{ kind === 'client' ? '设备凭据' : 'Actions API Key' }}</h2>
      <div class="actions">
        <select aria-label="凭据状态" class="status-filter" :value="status" @change="emit('filter', ($event.target as HTMLSelectElement).value)">
          <option value="">全部状态</option><option value="active">启用</option><option value="revoked">已撤销</option>
        </select>
        <button class="outline" @click="emit('refresh')">刷新</button>
      </div>
    </div>
    <p class="panel-body muted">
      {{ kind === 'client' ? '最近检查包含服务没有可用更新的情况。频繁检查的时间最多每分钟记录一次。' : '轮换时先更新工作流的 Secret，确认新 Key 上传成功后，再从新 Key 的记录撤销旧 Key。' }}
    </p>
    <p v-if="error" class="panel-body error" role="alert">{{ error }}</p>
    <p v-if="!credentials.length" class="panel-body muted">{{ status ? '没有符合此状态的凭据。' : '还没有凭据。' }}</p>
    <div v-else class="table-wrap">
      <table class="management-table credential-list responsive-table" role="table" aria-label="项目凭据">
        <thead role="rowgroup"><tr role="row"><th role="columnheader" scope="col">名称和备注</th><th role="columnheader" scope="col">状态</th><th role="columnheader" scope="col">创建时间</th>
          <th role="columnheader" scope="col">{{ kind === 'client' ? '最近成功检查' : '最近成功上传' }}</th><th role="columnheader" scope="col">撤销时间</th><th role="columnheader" scope="col">操作</th></tr></thead>
        <tbody role="rowgroup">
          <tr role="row" v-for="credential in credentials" :key="credential.id">
            <td role="cell">
              <strong>{{ credential.name }}</strong>
              <p v-if="credential.note" class="muted credential-note">{{ credential.note }}</p>
              <p v-if="credential.replacesName" class="muted">替换 {{ credential.replacesName }}</p>
              <p v-if="credential.replacementName" class="muted">正在由 {{ credential.replacementName }} 替换</p>
            </td>
            <td role="cell">
              <span class="status" :class="credential.revoked ? 'closed' : 'good'">{{ credential.revoked ? '已撤销' : '启用' }}</span>
              <p v-if="credential.rotationPending" class="muted">{{ credential.lastUsed ? '可完成轮换' : '等待首次成功上传' }}</p>
            </td>
            <td role="cell" data-label="创建时间">{{ date(credential.created) }}</td>
            <td role="cell" :data-label="kind === 'client' ? '最近成功检查' : '最近成功上传'">{{ credential.lastUsed === null ? '暂无记录' : date(credential.lastUsed) }}</td>
            <td role="cell" data-label="撤销时间">{{ credential.revoked === null ? '—' : date(credential.revoked) }}</td>
            <td role="cell">
              <div class="actions row-actions">
                <button class="text-button" @click="emit('action', 'credentialNote', credential)">备注</button>
                <template v-if="credential.revoked === null">
                  <button v-if="credential.rotationPending" class="text-button" :disabled="credential.lastUsed === null" @click="emit('action', 'completeRotation', credential)">撤销旧 Key</button>
                  <button v-else-if="kind === 'upload' && !credential.replacementName" class="text-button" @click="emit('action', 'rotate', credential)">轮换</button>
                  <button class="text-button text-danger" @click="emit('action', 'revoke', credential)">{{ credential.rotationPending ? '撤销新 Key' : '撤销' }}</button>
                </template>
                <button v-else type="button" class="text-button text-danger" :disabled="Boolean(hiding)"
                        @click="emit('hide', credential)">{{ hiding === credential.id ? '删除中…' : '删除' }}</button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>
