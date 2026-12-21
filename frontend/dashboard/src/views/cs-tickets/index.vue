<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { message } from 'ant-design-vue'
import { PlusOutlined } from '@ant-design/icons-vue'
import { services, type orderv1_Order, type registrationv1_Registration, type systemv1_CSTicket } from '../../services'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { formatTime } from '../../utils/format'
import { loadAllOrders, loadAllRegistrations, orderLabel, registrationLabel } from '../../utils/lookups'
import {
  CS_TICKET_STATUS_COLORS,
  CS_TICKET_STATUS_LABELS,
  CS_TICKET_TYPE_LABELS,
  colorOf,
  labelOf,
  toOptions,
} from '../../utils/labels'

const status = ref<string | undefined>()
const type = ref<string | undefined>()

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<systemv1_CSTicket>(
  async (pageToken) => {
    const res = await services.system.ListCSTickets({
      pageSize: 20,
      pageToken,
      status: status.value,
      type: type.value,
    })
    return { rows: res.tickets ?? [], nextPageToken: res.nextPageToken }
  },
)

onMounted(load)

const columns = [
  { title: '类型', dataIndex: 'type', key: 'type', width: 130 },
  { title: '用户', dataIndex: 'userName', key: 'userName', width: 110 },
  { title: '手机号', dataIndex: 'phoneMasked', key: 'phoneMasked', width: 130 },
  { title: '诉求内容', dataIndex: 'content', key: 'content' },
  { title: '状态', dataIndex: 'status', key: 'status', width: 100 },
  { title: '登记人', dataIndex: 'createdByName', key: 'createdByName', width: 100 },
  { title: '备注', dataIndex: 'remark', key: 'remark' },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt', width: 150 },
  { title: '操作', key: 'action', width: 100 },
]

const createOpen = ref(false)
const optionsLoading = ref(false)
const orders = ref<orderv1_Order[]>([])
const registrations = ref<registrationv1_Registration[]>([])
const createForm = reactive({
  type: 'refund',
  userName: '',
  phone: '',
  content: '',
  relatedOrderId: undefined as string | undefined,
  relatedRegistrationId: undefined as string | undefined,
})

async function loadTicketOptions() {
  if (optionsLoading.value) return
  optionsLoading.value = true
  try {
    const [orderList, regList] = await Promise.all([loadAllOrders(), loadAllRegistrations()])
    orders.value = orderList
    registrations.value = regList
  } finally {
    optionsLoading.value = false
  }
}

function openCreate() {
  createForm.type = 'refund'
  createForm.userName = ''
  createForm.phone = ''
  createForm.content = ''
  createForm.relatedOrderId = undefined
  createForm.relatedRegistrationId = undefined
  createOpen.value = true
  void loadTicketOptions()
}

async function create() {
  if (!createForm.phone.trim() || !createForm.content.trim()) {
    message.warning('请填写手机号与诉求内容')
    return
  }
  await services.system.CreateCSTicket({
    type: createForm.type,
    userName: createForm.userName.trim(),
    phone: createForm.phone.trim(),
    content: createForm.content.trim(),
    relatedOrderId: createForm.relatedOrderId || undefined,
    relatedRegistrationId: createForm.relatedRegistrationId || undefined,
  })
  message.success('工单已登记')
  createOpen.value = false
  await load()
}

const editingCurrent = ref<string | undefined>()
const updateOpen = ref(false)
const updateForm = reactive({ id: '', status: 'processing', remark: '' })

function openUpdate(record: systemv1_CSTicket) {
  if (!record.id) return
  updateForm.id = record.id
  updateForm.status = record.status === 'pending' ? 'processing' : 'done'
  updateForm.remark = record.remark || ''
  updateOpen.value = true
}

function openUpdateFrom(record: systemv1_CSTicket) {
  editingCurrent.value = record.status
  openUpdate(record)
}

function statusOptions(current?: string) {
  if (current === 'pending') return [{ label: '处理中', value: 'processing' }, { label: '已完成', value: 'done' }, { label: '待处理', value: 'pending' }]
  if (current === 'processing') return [{ label: '已完成', value: 'done' }, { label: '处理中', value: 'processing' }]
  return [{ label: '已完成', value: 'done' }]
}

async function saveUpdate() {
  await services.system.UpdateCSTicket({
    id: updateForm.id,
    status: updateForm.status,
    remark: updateForm.remark.trim(),
  })
  message.success('工单已更新')
  updateOpen.value = false
  await load()
}

</script>

<template>
  <div>
    <PageHeader title="客服工单" subtitle="登记用户诉求并跟进流转状态。">
      <template #extra>
        <a-button type="primary" @click="openCreate">
          <template #icon><PlusOutlined /></template>
          登记工单
        </a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-select v-model:value="status" allow-clear placeholder="状态" style="width: 120px" :options="toOptions(CS_TICKET_STATUS_LABELS)" />
          <a-select v-model:value="type" allow-clear placeholder="类型" style="width: 140px" :options="toOptions(CS_TICKET_TYPE_LABELS)" />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'type'">{{ labelOf(CS_TICKET_TYPE_LABELS, record.type) }}</template>
            <template v-else-if="column.key === 'content'"><span class="ellipsis">{{ record.content }}</span></template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="colorOf(CS_TICKET_STATUS_COLORS, record.status)">{{ labelOf(CS_TICKET_STATUS_LABELS, record.status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'remark'"><span class="ellipsis">{{ record.remark }}</span></template>
            <template v-else-if="column.key === 'createdAt'">{{ formatTime(record.createdAt) }}</template>
            <template v-else-if="column.key === 'action'">
              <a-button
                type="link"
                size="small"
                @click="openUpdateFrom(record)"
              >处理</a-button>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-modal v-model:open="createOpen" title="登记客服工单" @ok="create">
      <a-form layout="vertical">
        <a-form-item label="类型" required>
          <a-select v-model:value="createForm.type" :options="toOptions(CS_TICKET_TYPE_LABELS)" />
        </a-form-item>
        <a-form-item label="用户姓名"><a-input v-model:value="createForm.userName" /></a-form-item>
        <a-form-item label="手机号" required><a-input v-model:value="createForm.phone" /></a-form-item>
        <a-form-item label="诉求内容" required><a-textarea v-model:value="createForm.content" :rows="3" /></a-form-item>
        <a-form-item label="关联订单（选填）">
          <a-select
            v-model:value="createForm.relatedOrderId"
            allow-clear
            show-search
            option-filter-prop="label"
            :loading="optionsLoading"
            placeholder="搜索并选择订单"
            :options="orders.map((o) => ({ label: orderLabel(o), value: o.id }))"
          />
        </a-form-item>
        <a-form-item label="关联报名单（选填）">
          <a-select
            v-model:value="createForm.relatedRegistrationId"
            allow-clear
            show-search
            option-filter-prop="label"
            :loading="optionsLoading"
            placeholder="搜索并选择报名单"
            :options="registrations.map((r) => ({ label: registrationLabel(r), value: r.id }))"
          />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="updateOpen" title="处理客服工单" @ok="saveUpdate">
      <a-form layout="vertical">
        <a-form-item label="状态">
          <a-select v-model:value="updateForm.status" :options="statusOptions(editingCurrent)" />
        </a-form-item>
        <a-form-item label="跟进备注">
          <a-textarea v-model:value="updateForm.remark" :rows="3" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>
