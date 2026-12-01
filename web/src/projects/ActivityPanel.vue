<script setup lang="ts">
import { reactive, watch } from 'vue'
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
  signing_required: '项目缺少签名密钥',
}
</script>

<template>
  <div class="project-header overview-header">
    <h1>操作记录</h1>
    <button class="outline" @click="emit('refresh')">刷新</button>
  </div>

  <form class="filters" aria-label="筛选操作记录" @submit.prevent="emit('filter', { ...draft })">
    <label>项目标识<input v-model.trim="draft.project" list="activity-projects" maxlength="36" pattern="[a-z0-9](?:[a-z0-9\-]{0,34}[a-z0-9])?" placeholder="全部项目"></label>
    <datalist id="activity-projects">
      <option v-for="project in projects" :key="project.slug" :value="project.slug">{{ project.name }}</option>
    </datalist>
    <label>操作
      <select v-model="draft.action">
        <option value="">全部操作</option>
        <option v-for="(name, id) in activityLabels" :key="id" :value="id">{{ name }}</option>
      </select>
    </label>
    <label>开始日期<input v-model="draft.from" type="date" :max="draft.to || undefined"></label>
    <label>结束日期<input v-model="draft.to" type="date" :min="draft.from || undefined"></label>
    <button class="outline">筛选</button>
    <button v-if="filters.project || filters.action || filters.from || filters.to" type="button" class="quiet" @click="emit('filter', { project: '', action: '', from: '', to: '' })">清除筛选</button>
  </form>
  <section class="panel">
    <h2 class="panel-title">操作明细</h2>
    <p v-if="!items.length" class="panel-body muted">没有符合当前条件的操作记录。</p>
    <div v-else class="table-wrap">
      <table class="management-table activity-list responsive-table" role="table" aria-label="操作明细">
        <thead role="rowgroup"><tr role="row"><th role="columnheader" scope="col">时间</th><th role="columnheader" scope="col">项目</th><th role="columnheader" scope="col">操作</th><th role="columnheader" scope="col">对象</th><th role="columnheader" scope="col">来源和操作者</th><th role="columnheader" scope="col">结果</th></tr></thead>
        <tbody role="rowgroup">
          <tr role="row" v-for="event in items" :key="event.id">
            <td role="cell" data-label="时间">{{ date(event.at) }}</td>
            <td role="cell" data-label="项目"><a :href="releaseLink(event.project)">{{ event.project }}</a></td>
            <td role="cell" data-label="操作">{{ activityLabels[event.action] ?? event.action }}</td>
            <td role="cell" data-label="对象">
              <a v-if="event.tag && (event.action !== 'artifact_rejected' || event.source === 'web')" :href="releaseLink(event.project, event.tag)">{{ event.subject }}</a>
              <span v-else :title="event.subjectId">{{ event.subject }}</span>
            </td>
            <td role="cell" data-label="来源和操作者">{{ event.source === 'actions' ? 'GitHub Actions' : '网页' }}<p class="muted" :title="event.actorId">{{ event.actor || '管理员' }}</p></td>
            <td role="cell" data-label="结果">
              <span class="status" :class="event.result === 'success' ? 'good' : 'pending'">{{ event.result === 'success' ? '成功' : '已拒绝' }}</span>
              <p v-if="event.code" class="muted">{{ errors[event.code] ?? event.code }}</p>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>
