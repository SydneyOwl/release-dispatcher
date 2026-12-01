<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { t } from '../i18n'
import { APIError, request } from '../api'

interface Binding {
  configured: boolean
  repository: string
  workflow: string
  tagPrefix: string
  hasToken: boolean
}

const props = defineProps<{ slug: string }>()
const emit = defineEmits<{ loginRequired: [error: APIError] }>()
const path = computed(() => `/projects/${props.slug}/github`)
const binding = ref<Binding>()
const repository = ref('')
const workflow = ref('')
const tagPrefix = ref('')
const token = ref('')
const clearToken = ref(false)
const confirmRemoval = ref(false)
const busy = ref(false)
const error = ref('')
const notice = ref('')
const keptToken = computed(() => binding.value?.hasToken && repository.value.trim().toLowerCase() === binding.value.repository)

function apply(value: Binding) {
  binding.value = value
  repository.value = value.repository
  workflow.value = value.workflow
  tagPrefix.value = value.tagPrefix
  token.value = ''
  clearToken.value = false
  confirmRemoval.value = false
}

async function perform(operation: () => Promise<void>) {
  busy.value = true
  error.value = ''
  notice.value = ''
  try {
    await operation()
  } catch (cause) {
    if (cause instanceof APIError && cause.code === 'login_required') emit('loginRequired', cause)
    else error.value = cause instanceof Error ? cause.message : 'GitHub Actions 设置暂不可用。'
  } finally {
    busy.value = false
  }
}

const load = () => perform(async () => apply(await request<Binding>(path.value)))
const save = () => perform(async () => {
  const updated = await request<Binding>(path.value, 'PUT', {
    repository: repository.value.trim(), workflow: workflow.value.trim(), tagPrefix: tagPrefix.value.trim(),
    token: keptToken.value && clearToken.value ? '' : token.value.trim() || undefined,
  })
  apply(updated)
  notice.value = '已验证并保存绑定。'
})
const remove = () => perform(async () => {
  await request<void>(path.value, 'DELETE')
  apply({ configured: false, repository: '', workflow: '', tagPrefix: '', hasToken: false })
  notice.value = '已解除绑定。'
})
onMounted(load)
</script>

<template>
  <section class="panel settings-panel">
    <div class="content-heading">
      <div><h2>{{ t('GitHub Actions 构建状态') }}</h2><p class="muted">{{ t('绑定后可在版本发布页查看最近的 Workflow 运行。') }}</p></div>
      <span v-if="binding" class="status" :class="binding.configured ? 'good' : 'closed'">{{ binding.configured ? t('已绑定') : t('未绑定') }}</span>
    </div>
    <form v-if="binding" @submit.prevent="save">
      <fieldset class="github-fields" :disabled="busy">
        <label>{{ t('GitHub 仓库') }}<input v-model="repository" placeholder="owner/repo" maxlength="140" spellcheck="false" required></label>
        <label>Workflow<input v-model="workflow" :placeholder="t('release.yml 或 Workflow 编号')" maxlength="132" spellcheck="false" required></label>
        <label>{{ t('发布 Tag 前缀（可选）') }}<input v-model="tagPrefix" :placeholder="t('例如 kv-app-v')" maxlength="80" spellcheck="false"></label>
        <label>{{ t('GitHub Token（公开仓库可留空）') }}
          <input v-model="token" type="password" autocomplete="new-password" maxlength="255"
                 :placeholder="keptToken ? t('留空保留现有 Token') : t('私有仓库需要 Actions 读取权限')"
                 :disabled="keptToken && clearToken">
        </label>
        <label v-if="keptToken" class="checkbox-label"><input v-model="clearToken" type="checkbox"> {{ t('清除已存 Token，改为匿名查询') }}</label>
        <div class="actions">
          <button class="primary">{{ busy ? t('处理中…') : t('验证并保存') }}</button>
          <template v-if="binding.configured">
            <button v-if="!confirmRemoval" type="button" class="quiet" @click="confirmRemoval = true">{{ t('解除绑定') }}</button>
            <template v-else>
              <button type="button" class="outline text-danger" @click="remove">{{ t('确认解除绑定') }}</button>
              <button type="button" class="quiet" @click="confirmRemoval = false">{{ t('取消') }}</button>
            </template>
          </template>
        </div>
      </fieldset>
    </form>
    <p v-else-if="busy" class="muted" role="status">{{ t('正在加载绑定…') }}</p>
    <button v-else type="button" class="outline github-retry" @click="load">{{ t('重新加载') }}</button>
    <p v-if="error" class="error" role="alert">{{ t(error) }}</p>
    <p v-if="notice" class="muted" role="status">{{ t(notice) }}</p>
  </section>
</template>
