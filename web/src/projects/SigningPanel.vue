<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { t } from '../i18n'
import { date } from '../format'
import { updateVariablePrefix, type Project, type Signing, type SigningKey } from './types'

const props = defineProps<{ project: Project; signing: Signing | null; history: SigningKey[] }>()
const emit = defineEmits<{ export: []; revoke: []; settings: [] }>()
const variable = computed(() => `${updateVariablePrefix(props.project.target)}_UPDATE_PUBLIC_KEY`)
const copyState = ref('')
watch(() => props.signing?.fingerprint, () => copyState.value = '')

async function copyFingerprint() {
  if (!props.signing) return
  try {
    await navigator.clipboard.writeText(props.signing.fingerprint)
    copyState.value = 'copied'
  } catch {
    copyState.value = 'failed'
  }
}
</script>

<template>
  <div class="signing-layout">
    <div class="signing-top">
      <section class="panel settings-panel signing-card">
        <div class="content-heading">
          <div class="signing-identity">
            <span class="signing-symbol" aria-hidden="true"></span>
            <div>
              <h2>{{ t('当前签名密钥') }}</h2>
              <p class="muted">{{ signing ? signing.algorithm : 'Ed25519' }}</p>
            </div>
          </div>
          <span class="status" :class="signing ? 'good' : project.signingRevokedAt ? 'closed' : 'pending'">
            {{ signing ? t('生效中') : project.signingRevokedAt ? t('已撤销') : t('未生成') }}
          </span>
        </div>
        <template v-if="signing">
          <div class="fingerprint">
            <span class="fingerprint-label">{{ t('公钥指纹 · SHA-256') }}</span>
            <code>{{ signing.fingerprint }}</code>
            <button class="quiet config-copy" @click="copyFingerprint">{{ copyState === 'copied' ? t('已复制') : t('复制指纹') }}</button>
          </div>
          <p v-if="copyState === 'failed'" class="error" role="alert">{{ t('无法访问剪贴板，可以选中指纹手动复制。') }}</p>
          <div class="signing-footer">
            <p class="muted">{{ signing.created === null ? t('生成时间暂无记录') : t('生成于 {date}', { date: date(signing.created) }) }}</p>
            <button class="outline" @click="emit('export')">{{ t('查看和导出公钥') }}</button>
          </div>
        </template>
        <p v-else-if="project.signingRevokedAt" class="muted">{{ t('最近撤销于 {date}。', { date: date(project.signingRevokedAt) }) }}</p>
        <p v-else class="muted">{{ t('生成密钥后，服务会使用它给每次发布的更新清单签名。') }}</p>
      </section>

      <section class="panel settings-panel signing-guide">
        <div class="content-heading"><div><h2>{{ t('客户端信任') }}</h2><p class="muted">{{ t('在构建时写入公钥，设备用它验证更新。') }}</p></div></div>
        <pre class="config-inline"><code>{{ variable }}</code></pre>
        <p class="muted">{{ t('更换公钥后，先手动为设备安装内置新公钥的客户端，再发布更高构建号的版本。') }}</p>
        <button class="text-button" @click="emit('settings')">{{ t('查看构建配置') }} <span aria-hidden="true">→</span></button>
      </section>
    </div>

    <section class="panel signing-history">
      <div class="content-heading"><div><h2>{{ t('撤销历史') }}</h2></div></div>
      <p v-if="!history.length" class="history-empty muted">{{ t('暂无已撤销的密钥。') }}</p>
      <div v-else class="table-wrap">
        <table class="management-table signing-list responsive-table" role="table" :aria-label="t('签名撤销记录')">
          <thead role="rowgroup"><tr role="row"><th role="columnheader" scope="col">{{ t('公钥指纹') }}</th><th role="columnheader" scope="col">{{ t('生成时间') }}</th><th role="columnheader" scope="col">{{ t('撤销时间') }}</th></tr></thead>
          <tbody role="rowgroup"><tr role="row" v-for="key in history" :key="key.fingerprint">
            <td role="cell" :data-label="t('公钥指纹')"><code>{{ key.fingerprint }}</code></td><td role="cell" :data-label="t('生成时间')">{{ key.created === null ? t('暂无记录') : date(key.created) }}</td>
            <td role="cell" :data-label="t('撤销时间')">{{ key.revoked === null ? '—' : date(key.revoked) }}</td>
          </tr></tbody>
        </table>
      </div>
    </section>

    <section v-if="signing" class="signing-revoke">
      <div><h2>{{ t('撤销当前密钥') }}</h2><p class="muted">{{ t('确认后，此项目所有在架版本会立即停止分发。') }}</p></div>
      <button class="outline text-danger" @click="emit('revoke')">{{ t('撤销签名密钥') }}</button>
    </section>
  </div>
</template>
