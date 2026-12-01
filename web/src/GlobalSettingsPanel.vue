<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { APIError, request } from './api'
import { t } from './i18n'
import type { GlobalSettings, Limits } from './settings'

const props = defineProps<{ config: GlobalSettings }>()
const emit = defineEmits<{ saved: [config: GlobalSettings]; reload: []; loginRequired: [error: APIError] }>()
const draft = reactive<Limits>({ ...props.config.values })
const busy = ref(false)
const error = ref('')
const conflict = ref(false)
const saved = ref(false)

interface Field { key: keyof Limits; label: string; unit: string }
const sections: { title: string; fields: Field[] }[] = [
  { title: 'Lua 脚本', fields: [
    { key: 'scriptSeconds', label: '运行时间上限', unit: '秒' },
    { key: 'scriptMemoryMiB', label: '子进程地址空间余量', unit: 'MiB' },
    { key: 'scriptSourceKiB', label: '脚本文件大小上限', unit: 'KiB' },
    { key: 'scriptChunkKiB', label: '单次读取大小上限', unit: 'KiB' },
    { key: 'scriptReadMiB', label: '单次校验总读取量上限', unit: 'MiB' },
    { key: 'scriptZIPEntries', label: 'ZIP 条目数量上限', unit: '个' },
  ] },
  { title: '产物上传', fields: [
    { key: 'desktopUploadMiB', label: '单个产物大小上限', unit: 'MiB' },
  ] },
]
const keys = sections.flatMap(section => section.fields.map(field => field.key))
const dirty = computed(() => keys.some(key => draft[key] !== props.config.values[key]))

watch(() => props.config, config => Object.assign(draft, config.values))

function reset() {
  Object.assign(draft, props.config.defaults)
  error.value = ''
  saved.value = false
}

async function save() {
  if (!dirty.value || busy.value || conflict.value) return
  busy.value = true
  error.value = ''
  saved.value = false
  try {
    const config = await request<GlobalSettings>('/settings', 'PUT', { revision: props.config.revision, values: draft })
    emit('saved', config)
    saved.value = true
  } catch (reason) {
    if (reason instanceof APIError && reason.code === 'login_required') {
      emit('loginRequired', reason)
      return
    }
    conflict.value = reason instanceof APIError && reason.code === 'global_settings_changed'
    error.value = reason instanceof Error ? reason.message : '保存失败，请重试。'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="project-header">
    <div>
      <h1>{{ t('全局设置') }}</h1>
      <p class="muted">{{ t('适用于所有项目。保存后，新开始的上传和校验会使用本页设置。') }}</p>
    </div>
  </div>
  <form class="global-settings" @submit.prevent="save" @input="saved = false">
    <section v-for="section in sections" :key="section.title" class="panel settings-panel">
      <h2>{{ t(section.title) }}</h2>
      <div class="global-setting-fields">
        <label v-for="field in section.fields" :key="field.key">
          {{ t(field.label) }}
          <span class="global-setting-value">
            <input v-model.number="draft[field.key]" type="number" step="1" required
                   :min="config.bounds[field.key].min" :max="config.bounds[field.key].max" :disabled="busy || conflict">
            <span class="muted">{{ t(field.unit) }}</span>
          </span>
          <span class="muted">{{ t('默认 {value}', { value: config.defaults[field.key] }) }}</span>
        </label>
      </div>
    </section>
    <p v-if="error" class="error" role="alert">{{ t(error) }}</p>
    <p v-if="saved" class="notice" role="status">{{ t('全局设置已保存。') }}</p>
    <div class="actions">
      <button type="submit" class="primary" :disabled="!dirty || busy || conflict">{{ busy ? t('正在保存…') : t('保存设置') }}</button>
      <button type="button" class="outline" :disabled="busy || conflict" @click="reset">{{ t('填入默认值') }}</button>
      <button v-if="conflict" type="button" class="outline" @click="emit('reload')">{{ t('加载最新设置') }}</button>
    </div>
  </form>
</template>
