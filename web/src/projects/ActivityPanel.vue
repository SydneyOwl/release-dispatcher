<script setup lang="ts">
import { reactive, watch } from 'vue'
import { t } from '../i18n'
import { date } from '../format'
import { activityLabels, type Activity, type ActivityFilters } from './types'

const props = defineProps<{
  items: Activity[]
  filters: ActivityFilters
  releaseLink: (slug: string, tag?: string) => string
  projects: { slug: string; name: string }[]
}>()
const emit = defineEmits<{ filter: [value: ActivityFilters]; refresh: [] }>()
const draft = reactive({ ...props.filters })
watch(() => props.filters, value => Object.assign(draft, value))

const errors: Record<string, string> = {
  invalid_content_type: '产物格式错误',
  artifact_too_large: '产物超过大小限制',
  incomplete_upload: '上传未完成',
  empty_artifact: '产物为空',
  invalid_elf: 'ARM ELF 格式不符合要求',
  wrong_kindle_identity: 'Kindle 版本或公钥不匹配',
  invalid_apk: 'APK 格式无效',
  wrong_apk_identity: 'APK 包名、架构或版本不匹配',
  wrong_apk_certificate: 'APK 签名或证书不符合要求',
  invalid_esp32_image: 'ESP32 应用固件格式或校验和无效',
  wrong_esp32_chip: 'ESP32 芯片型号不匹配',
  signing_required: '项目缺少签名密钥',
}
</script>

<template>
  <div class="project-header overview-header">
    <h1>{{ t('操作记录') }}</h1>
    <button class="outline" @click="emit('refresh')">{{ t('刷新') }}</button>
  </div>

  <form class="filters" :aria-label="t('筛选操作记录')" @submit.prevent="emit('filter', { ...draft })">
    <label>{{ t('项目标识') }}<input v-model.trim="draft.project" list="activity-projects" maxlength="36" pattern="[a-z0-9](?:[a-z0-9\-]{0,34}[a-z0-9])?" :placeholder="t('全部项目')"></label>
    <datalist id="activity-projects">
      <option v-for="project in projects" :key="project.slug" :value="project.slug">{{ project.name }}</option>
    </datalist>
    <label>{{ t('操作') }}
      <select v-model="draft.action">
        <option value="">{{ t('全部操作') }}</option>
        <option v-for="(name, id) in activityLabels" :key="id" :value="id">{{ t(name) }}</option>
      </select>
    </label>
    <label>{{ t('开始日期') }}<input v-model="draft.from" type="date" :max="draft.to || undefined"></label>
    <label>{{ t('结束日期') }}<input v-model="draft.to" type="date" :min="draft.from || undefined"></label>
    <button class="outline">{{ t('筛选') }}</button>
    <button v-if="filters.project || filters.action || filters.from || filters.to" type="button" class="quiet" @click="emit('filter', { project: '', action: '', from: '', to: '' })">{{ t('清除筛选') }}</button>
  </form>
  <section class="panel">
    <h2 class="panel-title">{{ t('操作明细') }}</h2>
    <p v-if="!items.length" class="panel-body muted">{{ t('没有符合当前条件的操作记录。') }}</p>
    <div v-else class="table-wrap">
      <table class="management-table activity-list responsive-table" role="table" :aria-label="t('操作明细')">
        <thead role="rowgroup"><tr role="row"><th role="columnheader" scope="col">{{ t('时间') }}</th><th role="columnheader" scope="col">{{ t('项目') }}</th><th role="columnheader" scope="col">{{ t('操作') }}</th><th role="columnheader" scope="col">{{ t('对象') }}</th><th role="columnheader" scope="col">{{ t('来源和操作者') }}</th><th role="columnheader" scope="col">{{ t('结果') }}</th></tr></thead>
        <tbody role="rowgroup">
          <tr role="row" v-for="event in items" :key="event.id">
            <td role="cell" :data-label="t('时间')">{{ date(event.at) }}</td>
            <td role="cell" :data-label="t('项目')"><a :href="releaseLink(event.project)">{{ event.project }}</a></td>
            <td role="cell" :data-label="t('操作')">{{ t(activityLabels[event.action] ?? event.action) }}</td>
            <td role="cell" :data-label="t('对象')">
              <a v-if="event.tag && (event.action !== 'artifact_rejected' || event.source === 'web')" :href="releaseLink(event.project, event.tag)">{{ event.subject }}</a>
              <span v-else :title="event.subjectId">{{ event.subject }}</span>
              <p v-if="event.action.startsWith('backup_') && event.subjectId" class="muted"><code>{{ event.subjectId }}</code></p>
            </td>
            <td role="cell" :data-label="t('来源和操作者')">{{ event.source === 'actions' ? event.ciPlatform || 'CI' : t(event.source === 'device' ? '设备' : '网页') }}<p class="muted" :title="event.actorId">{{ event.actor || t('管理员') }}</p></td>
            <td role="cell" :data-label="t('结果')">
              <span class="status" :class="event.result === 'success' ? 'good' : 'pending'">{{ event.result === 'success' ? t('成功') : t('已拒绝') }}</span>
              <p v-if="event.code" class="muted">{{ t(errors[event.code] ?? event.code) }}</p>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>
