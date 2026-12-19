<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { message } from 'ant-design-vue'
import { PlusOutlined } from '@ant-design/icons-vue'
import { services, type messagev1_MessageLog } from '../../services'
import { useAuthStore } from '../../stores/auth'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { formatTime } from '../../utils/format'
import {
  MESSAGE_STATUS_COLORS,
  MESSAGE_STATUS_LABELS,
  colorOf,
  labelOf,
  toOptions,
} from '../../utils/labels'

const auth = useAuthStore()
const scene = ref('')
const status = ref<string | undefined>()
const targetType = ref('')
const targetId = ref('')
const dispatching = ref(false)

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<messagev1_MessageLog>(
  async (pageToken) => {
    const res = await services.message.ListMessages({
      pageSize: 20,
      pageToken,
      scene: scene.value.trim(),
      status: status.value,
      targetType: targetType.value.trim(),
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

const createOpen = ref(false)
const form = reactive({
  scene: '',
  targetType: '',
  targetId: '',
  userId: '',
  phone: '',
  template: '',
  dedupeKey: '',
  scheduledAt: undefined as string | undefined,
})

function openCreate() {
  form.scene = ''
  form.targetType = ''
  form.targetId = ''
  form.userId = ''
  form.phone = ''
  form.template = ''
  form.dedupeKey = ''
  form.scheduledAt = undefined
  createOpen.value = true
}

async function createMessage() {
  if (!form.scene.trim() || !form.targetType.trim() || !form.targetId.trim()) {
    message.warning('请填写场景、目标类型与目标 ID')
    return
  }
  await services.message.CreateMessage({
    scene: form.scene.trim(),
    targetType: form.targetType.trim(),
    targetId: form.targetId.trim(),
    userId: form.userId.trim() || undefined,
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
          <a-input v-model:value="scene" allow-clear placeholder="场景（如 lottery_result）" style="width: 200px" @press-enter="reload" />
          <a-select v-model:value="status" allow-clear placeholder="状态" style="width: 120px" :options="toOptions(MESSAGE_STATUS_LABELS)" />
          <a-input v-model:value="targetType" allow-clear placeholder="目标类型" style="width: 140px" @press-enter="reload" />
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
        <a-form-item label="场景" required><a-input v-model:value="form.scene" placeholder="如 lottery_result" /></a-form-item>
        <a-form-item label="目标类型" required><a-input v-model:value="form.targetType" placeholder="如 registration" /></a-form-item>
        <a-form-item label="目标 ID" required><a-input v-model:value="form.targetId" placeholder="UUID" /></a-form-item>
        <a-form-item label="用户 ID（选填）"><a-input v-model:value="form.userId" /></a-form-item>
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
