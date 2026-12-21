<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { message } from 'ant-design-vue'
import { PlusOutlined } from '@ant-design/icons-vue'
import { services, type messagev1_MessageLog, type playerv1_Player, type refundv1_RefundTicket, type registrationv1_Registration, type userv1_User } from '../../services'
import { useAuthStore } from '../../stores/auth'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { formatTime } from '../../utils/format'
import { loadAllPlayers, loadAllRefundTickets, loadAllRegistrations, loadAllUsers, registrationLabel, userLabel } from '../../utils/lookups'
import {
  MESSAGE_STATUS_COLORS,
  MESSAGE_STATUS_LABELS,
  colorOf,
  labelOf,
  toOptions,
} from '../../utils/labels'

const auth = useAuthStore()
const scene = ref<string | undefined>()
const status = ref<string | undefined>()
const targetType = ref<string | undefined>()
const targetId = ref('')
const dispatching = ref(false)

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<messagev1_MessageLog>(
  async (pageToken) => {
    const res = await services.message.ListMessages({
      pageSize: 20,
      pageToken,
      scene: scene.value?.trim() || '',
      status: status.value,
      targetType: targetType.value || '',
      targetId: targetId.value.trim(),
    })
    return { rows: res.messages ?? [], nextPageToken: res.nextPageToken }
  },
)

onMounted(load)

const columns = [
  { title: '场景', dataIndex: 'scene', key: 'scene', width: 140 },
  { title: '目标', key: 'target', width: 180 },
  { title: '手机号', dataIndex: 'phoneMasked', key: 'phoneMasked', width: 130 },
  { title: '模板', dataIndex: 'template', key: 'template', width: 140 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 100 },
  { title: '尝试次数', dataIndex: 'attempts', key: 'attempts', width: 90 },
  { title: '计划发送', dataIndex: 'scheduledAt', key: 'scheduledAt', width: 140 },
  { title: '发送时间', dataIndex: 'sentAt', key: 'sentAt', width: 140 },
  { title: '操作', key: 'action', width: 100 },
]

const SCENE_OPTIONS = [
  { label: '抽签提醒（lottery_remind）', value: 'lottery_remind' },
  { label: '抽签结果（lottery_result）', value: 'lottery_result' },
  { label: '退款结果（refund_result）', value: 'refund_result' },
]

const TARGET_TYPE_OPTIONS = [
  { label: '报名单（registration）', value: 'registration' },
  { label: '退款工单（refund_ticket）', value: 'refund_ticket' },
  { label: '抽签条目（lottery_entry）', value: 'lottery_entry' },
  { label: '抽签场次（lottery_session）', value: 'lottery_session' },
  { label: '客服工单（cs_ticket）', value: 'cs_ticket' },
]

const createOpen = ref(false)
const optionsLoading = ref(false)
const players = ref<playerv1_Player[]>([])
const users = ref<userv1_User[]>([])
const registrations = ref<registrationv1_Registration[]>([])
const refundTickets = ref<refundv1_RefundTicket[]>([])
const form = reactive({
  scene: undefined as string | undefined,
  targetType: 'registration',
  targetId: '',
  userId: undefined as string | undefined,
  phone: '',
  template: '',
  dedupeKey: '',
  scheduledAt: undefined as string | undefined,
})

const targetSelectable = computed(() => ['registration', 'refund_ticket'].includes(form.targetType))
const targetOptions = computed(() => {
  if (form.targetType === 'registration') {
    return registrations.value.map((r) => {
      const p = players.value.find((x) => x.id === r.playerId)
      return { label: registrationLabel(r, p ? (p.name || p.playerNo) : undefined), value: r.id }
    })
  }
  if (form.targetType === 'refund_ticket') {
    return refundTickets.value.map((t) => ({
      label: `${t.ticketNo || t.id} · 订单 ${String(t.orderId || '').slice(0, 8)} · ${t.status || '-'}`,
      value: t.id,
    }))
  }
  return []
})

async function loadMessageOptions() {
  if (optionsLoading.value) return
  optionsLoading.value = true
  try {
    const [playerList, userList, regList, ticketList] = await Promise.all([
      loadAllPlayers(),
      loadAllUsers(),
      loadAllRegistrations(),
      loadAllRefundTickets(),
    ])
    players.value = playerList
    users.value = userList
    registrations.value = regList
    refundTickets.value = ticketList
  } finally {
    optionsLoading.value = false
  }
}

function openCreate() {
  form.scene = undefined
  form.targetType = 'registration'
  form.targetId = ''
  form.userId = undefined
  form.phone = ''
  form.template = ''
  form.dedupeKey = ''
  form.scheduledAt = undefined
  createOpen.value = true
  void loadMessageOptions()
}

function onTargetTypeChange() {
  form.targetId = ''
}

async function createMessage() {
  if (!form.scene || !form.targetType || !form.targetId.trim()) {
    message.warning('请选择场景、目标类型并填写目标')
    return
  }
  await services.message.CreateMessage({
    scene: form.scene,
    targetType: form.targetType,
    targetId: form.targetId.trim(),
    userId: form.userId || undefined,
    phone: form.phone.trim(),
    template: form.template.trim(),
    dedupeKey: form.dedupeKey.trim(),
    scheduledAt: form.scheduledAt ? new Date(form.scheduledAt).toISOString() : undefined,
  })
  message.success('消息已创建')
  createOpen.value = false
  await load()
}

async function send(record: messagev1_MessageLog) {
  if (!record.id) return
  await services.message.SendMessage({ id: record.id })
  message.success('已发送')
  await load()
}

async function dispatch() {
  dispatching.value = true
  try {
    const res = await services.message.DispatchMessages({ limit: 20 })
    message.success(`分发完成：成功 ${res.sent ?? 0}，失败 ${res.failed ?? 0}，总计 ${res.total ?? 0}`)
    await load()
  } finally {
    dispatching.value = false
  }
}
</script>

<template>
  <div>
    <PageHeader title="消息通知" subtitle="查看短信等通知发送记录，支持手动创建与分发。">
      <template #extra>
        <a-button v-if="auth.isAdmin" :loading="dispatching" @click="dispatch">分发到期消息</a-button>
        <a-button v-if="auth.isAdmin" type="primary" @click="openCreate">
          <template #icon><PlusOutlined /></template>
          新建消息
        </a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-select v-model:value="scene" allow-clear show-search placeholder="场景" style="width: 220px" :options="SCENE_OPTIONS" />
          <a-select v-model:value="status" allow-clear placeholder="状态" style="width: 120px" :options="toOptions(MESSAGE_STATUS_LABELS)" />
          <a-select v-model:value="targetType" allow-clear show-search placeholder="目标类型" style="width: 180px" :options="TARGET_TYPE_OPTIONS" />
          <a-input v-model:value="targetId" allow-clear placeholder="目标 ID" style="width: 240px" @press-enter="reload" />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'target'">
              <span class="mono">{{ record.targetType }} / {{ record.targetId }}</span>
            </template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="colorOf(MESSAGE_STATUS_COLORS, record.status)">{{ labelOf(MESSAGE_STATUS_LABELS, record.status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'scheduledAt'">{{ formatTime(record.scheduledAt) }}</template>
            <template v-else-if="column.key === 'sentAt'">{{ formatTime(record.sentAt) }}</template>
            <template v-else-if="column.key === 'action'">
              <a-button v-if="auth.isAdmin && record.status !== 'sent'" type="link" size="small" @click="send(record)">发送</a-button>
              <span v-else class="muted">-</span>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-modal v-model:open="createOpen" title="新建消息" @ok="createMessage">
      <a-form layout="vertical">
        <a-form-item label="场景" required>
          <a-select v-model:value="form.scene" show-search placeholder="请选择消息场景" :options="SCENE_OPTIONS" />
        </a-form-item>
        <a-form-item label="目标类型" required>
          <a-select v-model:value="form.targetType" :options="TARGET_TYPE_OPTIONS" @change="onTargetTypeChange" />
        </a-form-item>
        <a-form-item label="目标" required>
          <a-select
            v-if="targetSelectable"
            v-model:value="form.targetId"
            show-search
            option-filter-prop="label"
            :loading="optionsLoading"
            :placeholder="form.targetType === 'registration' ? '请选择报名单' : '请选择退款工单'"
            :options="targetOptions"
          />
          <a-input v-else v-model:value="form.targetId" placeholder="请输入目标 UUID" />
        </a-form-item>
        <a-form-item label="用户（选填）">
          <a-select
            v-model:value="form.userId"
            allow-clear
            show-search
            option-filter-prop="label"
            :loading="optionsLoading"
            placeholder="搜索并选择用户"
            :options="users.map((u) => ({ label: userLabel(u), value: u.id }))"
          />
        </a-form-item>
        <a-form-item label="手机号"><a-input v-model:value="form.phone" /></a-form-item>
        <a-form-item label="短信模板 CODE"><a-input v-model:value="form.template" /></a-form-item>
        <a-form-item label="幂等键 dedupeKey"><a-input v-model:value="form.dedupeKey" /></a-form-item>
        <a-form-item label="计划发送时间（选填）">
          <a-date-picker v-model:value="form.scheduledAt" show-time value-format="YYYY-MM-DDTHH:mm:ssZ" style="width: 100%" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>
