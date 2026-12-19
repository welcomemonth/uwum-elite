<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Modal, message } from 'ant-design-vue'
import { createEventGroup, services, type eventv1_Event, type eventv1_EventGroup } from '../../services'
import { useAuthStore } from '../../stores/auth'
import PageHeader from '../../components/PageHeader.vue'
import { downloadFile } from '../../services/request'
import { formatDate, formatMoney, formatTime } from '../../utils/format'
import {
  DANCE_TYPE_LABELS,
  EVENT_LEVEL_LABELS,
  EVENT_STATUS_COLORS,
  EVENT_STATUS_LABELS,
  GROUP_LEVELS,
  colorOf,
  labelOf,
  toOptions,
} from '../../utils/labels'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const eventId = route.params.id as string
const loading = ref(false)
const event = ref<eventv1_Event | undefined>()
const groups = ref<eventv1_EventGroup[]>([])
const exporting = ref(false)

const groupModalOpen = ref(false)
const groupForm = reactive({
  level: 'U11',
  danceType: 'classical',
  quota: 50,
  birthYearFrom: 2016,
  birthYearTo: 2018,
  enabled: true,
})

const quotaModalOpen = ref(false)
const quotaForm = reactive({ id: '', quota: 0 })
const levelDefaults: Record<string, [number, number]> = {
  U11: [2016, 2018],
  U13: [2014, 2015],
  U15: [2012, 2013],
}

function onLevelChange(level: string) {
  groupForm.level = level
  const range = levelDefaults[level]
  if (range) {
    groupForm.birthYearFrom = range[0]
    groupForm.birthYearTo = range[1]
  }
}

async function load() {
  loading.value = true
  try {
    const [eventRes, groupRes] = await Promise.all([
      services.event.GetEvent({ id: eventId }),
      services.eventGroup.ListEventGroups({ eventId }),
    ])
    event.value = eventRes
    groups.value = groupRes.groups ?? []
  } finally {
    loading.value = false
  }
}

onMounted(load)

const groupColumns = [
  { title: '组别', dataIndex: 'level', key: 'level', width: 80 },
  { title: '舞种', dataIndex: 'danceType', key: 'danceType', width: 120 },
  { title: '出生年份', key: 'birth', width: 130 },
  { title: '名额', dataIndex: 'quota', key: 'quota', width: 80 },
  { title: '已占', dataIndex: 'taken', key: 'taken', width: 80 },
  { title: '剩余', dataIndex: 'remaining', key: 'remaining', width: 80 },
  { title: '状态', dataIndex: 'enabled', key: 'enabled', width: 90 },
  { title: '操作', key: 'action', width: 220 },
]

function openCreateGroup() {
  onLevelChange('U11')
  groupForm.danceType = 'classical'
  groupForm.quota = 50
  groupForm.enabled = true
  groupModalOpen.value = true
}

async function createGroup() {
  await createEventGroup(eventId, {
    id: undefined,
    eventId,
    level: groupForm.level,
    danceType: groupForm.danceType,
    birthYearFrom: groupForm.birthYearFrom,
    birthYearTo: groupForm.birthYearTo,
    quota: groupForm.quota,
    taken: undefined,
    remaining: undefined,
    enabled: groupForm.enabled,
    createdAt: undefined,
    updatedAt: undefined,
  })
  message.success('组别已创建')
  groupModalOpen.value = false
  await load()
}

function openQuota(group: eventv1_EventGroup) {
  quotaForm.id = group.id || ''
  quotaForm.quota = group.quota || 0
  quotaModalOpen.value = true
}

async function saveQuota() {
  await services.eventGroup.UpdateEventGroupQuota({
    eventId,
    id: quotaForm.id,
    quota: quotaForm.quota,
  })
  message.success('名额已更新')
  quotaModalOpen.value = false
  await load()
}

async function toggleGroup(group: eventv1_EventGroup) {
  if (!group.id) return
  if (group.enabled) {
    Modal.confirm({
      title: '关闭组别',
      content: `关闭 ${group.level}·${labelOf(DANCE_TYPE_LABELS, group.danceType)} 后小程序端立即不可报名。`,
      okText: '关闭',
      cancelText: '取消',
      okButtonProps: { danger: true },
      onOk: async () => {
        await services.eventGroup.CloseEventGroup({ eventId, id: group.id as string })
        message.success('已关闭组别')
        await load()
      },
    })
  } else {
    await services.eventGroup.ReopenEventGroup({ eventId, id: group.id })
    message.success('已重新开放')
    await load()
  }
}

async function removeGroup(group: eventv1_EventGroup) {
  if (!group.id) return
  Modal.confirm({
    title: '删除组别',
    content: `确定删除 ${group.level}·${labelOf(DANCE_TYPE_LABELS, group.danceType)} 吗？`,
    okText: '删除',
    cancelText: '取消',
    okButtonProps: { danger: true },
    onOk: async () => {
      await services.eventGroup.DeleteEventGroup({ eventId, id: group.id as string })
      message.success('删除成功')
      await load()
    },
  })
}

async function publish() {
  if (!event.value?.id) return
  Modal.confirm({
    title: '发布赛事',
    content: '发布后小程序端立即可见，是否继续？',
    okText: '发布',
    cancelText: '取消',
    onOk: async () => {
      await services.event.PublishEvent({ id: eventId })
      message.success('已发布')
      await load()
    },
  })
}

async function offline() {
  Modal.confirm({
    title: '下架赛事',
    content: '下架后小程序端立即不可见、不可报名，已支付报名不受影响。',
    okText: '下架',
    cancelText: '取消',
    okButtonProps: { danger: true },
    onOk: async () => {
      await services.event.OfflineEvent({ id: eventId })
      message.success('已下架')
      await load()
    },
  })
}

async function exportRegistrations() {
  exporting.value = true
  try {
    await downloadFile(`v1/events/${eventId}/registrations/export`, 'registrations.xlsx')
    message.success('导出已开始')
  } finally {
    exporting.value = false
  }
}

async function exportArchive() {
  exporting.value = true
  try {
    await downloadFile(`v1/events/${eventId}/materials/archive`, 'materials.zip')
    message.success('归档导出已开始')
  } finally {
    exporting.value = false
  }
}
</script>

<template>
  <div>
    <PageHeader :title="event?.name || '赛事详情'" subtitle="赛事基本信息、时间线与组别配置。">
      <template #extra>
        <a-button @click="router.push('/events')">返回列表</a-button>
        <template v-if="auth.isAdmin && event">
          <a-button v-if="['draft', 'unpublished'].includes(event.status || '')" @click="router.push(`/events/edit/${eventId}`)">编辑</a-button>
          <a-button v-if="['draft', 'unpublished'].includes(event.status || '')" type="primary" @click="publish">发布</a-button>
          <a-button v-if="['registering', 'reg_closed'].includes(event.status || '')" danger @click="offline">下架</a-button>
          <a-button :loading="exporting" @click="exportRegistrations">导出名单</a-button>
          <a-button :loading="exporting" @click="exportArchive">导出媒体</a-button>
        </template>
      </template>
    </PageHeader>

    <a-card class="page-card" :loading="loading" style="margin-bottom: 16px">
      <template v-if="event">
        <div class="detail-grid">
          <div class="detail-item"><span class="label">状态</span><span class="value">
            <a-tag :color="colorOf(EVENT_STATUS_COLORS, event.status)">{{ labelOf(EVENT_STATUS_LABELS, event.status) }}</a-tag>
          </span></div>
          <div class="detail-item"><span class="label">级别</span><span class="value">{{ labelOf(EVENT_LEVEL_LABELS, event.level) }}</span></div>
          <div class="detail-item"><span class="label">赛季 ID</span><span class="value mono">{{ event.seasonId }}</span></div>
          <div class="detail-item"><span class="label">举办城市 / 地点</span><span class="value">{{ event.city || '-' }} / {{ event.venue || '-' }}</span></div>
          <div class="detail-item"><span class="label">比赛日期</span><span class="value">{{ formatDate(event.eventDate) }}</span></div>
          <div class="detail-item"><span class="label">报名费</span><span class="value">{{ formatMoney(event.fee) }}</span></div>
          <div class="detail-item"><span class="label">报名开始</span><span class="value">{{ formatTime(event.regStartAt) }}</span></div>
          <div class="detail-item"><span class="label">报名截止</span><span class="value">{{ formatTime(event.regEndAt) }}</span></div>
          <div class="detail-item"><span class="label">抽签时间</span><span class="value">{{ formatTime(event.lotteryAt) }}</span></div>
          <div class="detail-item"><span class="label">核对音频时间</span><span class="value">{{ formatTime(event.materialCheckAt) }}</span></div>
          <div class="detail-item"><span class="label">开始比赛</span><span class="value">{{ formatTime(event.startAt) }}</span></div>
          <div class="detail-item"><span class="label">不参与自动奖金</span><span class="value">{{ event.excludeFromPrize ? '是' : '否' }}</span></div>
        </div>
        <div v-if="event.refundPolicy || event.workDurationLimit || event.processDesc || event.honorDesc" class="section-title">规则与说明</div>
        <div class="detail-grid">
          <div v-if="event.workDurationLimit" class="detail-item"><span class="label">作品时长要求</span><span class="value">{{ event.workDurationLimit }}</span></div>
          <div v-if="event.refundPolicy" class="detail-item"><span class="label">退费政策</span><span class="value">{{ event.refundPolicy }}</span></div>
          <div v-if="event.processDesc" class="detail-item"><span class="label">比赛流程</span><span class="value">{{ event.processDesc }}</span></div>
          <div v-if="event.honorDesc" class="detail-item"><span class="label">荣誉与奖金</span><span class="value">{{ event.honorDesc }}</span></div>
        </div>
      </template>
    </a-card>

    <a-card title="组别配置" class="page-card">
      <template #extra>
        <a-button v-if="auth.isAdmin" type="primary" size="small" @click="openCreateGroup">新增组别</a-button>
      </template>
      <a-table :columns="groupColumns" :data-source="groups" :loading="loading" :pagination="false" row-key="id" size="small">
        <template #bodyCell="{ column, record }">
          <template v-if="column.key === 'danceType'">{{ labelOf(DANCE_TYPE_LABELS, record.danceType) }}</template>
          <template v-else-if="column.key === 'birth'">{{ record.birthYearFrom }}–{{ record.birthYearTo }}</template>
          <template v-else-if="column.key === 'enabled'">
            <a-tag :color="record.enabled ? 'success' : 'default'">{{ record.enabled ? '开放' : '已关闭' }}</a-tag>
          </template>
          <template v-else-if="column.key === 'action'">
            <a-space v-if="auth.isAdmin">
              <a-button type="link" size="small" @click="openQuota(record)">改名额</a-button>
              <a-button type="link" size="small" @click="toggleGroup(record)">{{ record.enabled ? '关闭' : '开放' }}</a-button>
              <a-button type="link" size="small" danger @click="removeGroup(record)">删除</a-button>
            </a-space>
            <span v-else>-</span>
          </template>
        </template>
      </a-table>
    </a-card>

    <a-modal v-model:open="groupModalOpen" title="新增组别" @ok="createGroup">
      <a-form layout="vertical">
        <a-form-item label="组别">
          <a-select :value="groupForm.level" :options="GROUP_LEVELS.map((v) => ({ label: v, value: v }))" @change="onLevelChange" />
        </a-form-item>
        <a-form-item label="舞种">
          <a-select v-model:value="groupForm.danceType" :options="toOptions(DANCE_TYPE_LABELS)" />
        </a-form-item>
        <a-form-item label="名额">
          <a-input-number v-model:value="groupForm.quota" :min="1" style="width: 100%" />
        </a-form-item>
        <a-row :gutter="12">
          <a-col :span="12">
            <a-form-item label="出生年份起">
              <a-input-number v-model:value="groupForm.birthYearFrom" style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item label="出生年份止">
              <a-input-number v-model:value="groupForm.birthYearTo" style="width: 100%" />
            </a-form-item>
          </a-col>
        </a-row>
        <a-form-item label="开放报名">
          <a-switch v-model:checked="groupForm.enabled" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="quotaModalOpen" title="调整名额" @ok="saveQuota">
      <a-form layout="vertical">
        <a-form-item label="名额上限">
          <a-input-number v-model:value="quotaForm.quota" :min="0" style="width: 100%" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>
