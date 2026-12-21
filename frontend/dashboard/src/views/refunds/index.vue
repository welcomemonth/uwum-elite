<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import { PlusOutlined, SearchOutlined } from '@ant-design/icons-vue'
import { services, type eventv1_Event, type orderv1_Order, type refundv1_RefundCandidate, type refundv1_RefundTicket } from '../../services'
import { useAuthStore } from '../../stores/auth'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { centsToYuan, formatMoney, formatTime, yuanToCents } from '../../utils/format'
import { celEq, joinFilter } from '../../utils/filter'
import { loadAllOrders, orderLabel } from '../../utils/lookups'
import {
  DANCE_TYPE_LABELS,
  REFUND_STATUS_COLORS,
  REFUND_STATUS_LABELS,
  colorOf,
  labelOf,
  toOptions,
} from '../../utils/labels'

const auth = useAuthStore()
const keyword = ref('')
const status = ref<string | undefined>()
const orderId = ref<string | undefined>()

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<refundv1_RefundTicket>(
  async (pageToken) => {
    const res = await services.refund.ListRefundTickets({
      pageSize: 20,
      pageToken,
      filter: joinFilter([
        keyword.value.trim() ? celEq('ticket_no', keyword.value.trim()) : '',
        orderId.value ? celEq('order_id', orderId.value) : '',
        celEq('status', status.value),
      ]),
      orderBy: 'created_at desc',
    })
    return { rows: res.refundTickets ?? [], nextPageToken: res.nextPageToken }
  },
)

const events = ref<eventv1_Event[]>([])
const orders = ref<orderv1_Order[]>([])

async function loadEvents() {
  const [eventRes, orderList] = await Promise.all([
    services.event.ListEvents({
      pageSize: 100,
      pageToken: undefined,
      filter: undefined,
      orderBy: 'created_at desc',
    }),
    loadAllOrders(),
  ])
  events.value = eventRes.events ?? []
  orders.value = orderList
}

onMounted(async () => {
  await Promise.all([loadEvents(), load()])
})

const columns = [
  { title: '工单号', dataIndex: 'ticketNo', key: 'ticketNo' },
  { title: '订单 ID', dataIndex: 'orderId', key: 'orderId' },
  { title: '申请人', dataIndex: 'applicant', key: 'applicant', width: 100 },
  { title: '诉求', dataIndex: 'reason', key: 'reason' },
  { title: '金额', dataIndex: 'amount', key: 'amount', width: 100 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 110 },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt', width: 140 },
  { title: '操作', key: 'action', width: 230 },
]

// 新建工单：按赛事选择已支付选手，退款金额不得超过实付金额
const createOpen = ref(false)
const createForm = reactive({
  eventId: undefined as string | undefined,
  candidateId: '',
  reason: '',
  applicant: '',
  amountYuan: 0,
})
const candidates = ref<refundv1_RefundCandidate[]>([])
const candidatesLoading = ref(false)

const selectedCandidate = computed(() =>
  candidates.value.find((c) => c.registrationId === createForm.candidateId),
)

const candidateOptions = computed(() =>
  candidates.value.map((c) => {
    const parts = [
      c.playerName || '未命名选手',
      c.playerNo ? `(${c.playerNo})` : '',
      `${c.level || '-'} · ${labelOf(DANCE_TYPE_LABELS, c.danceType)}`,
      `订单 ${c.orderNo || '-'}`,
      `实付 ${formatMoney(c.paidAmount)}`,
    ]
    return { label: parts.filter(Boolean).join(' · '), value: c.registrationId as string }
  }),
)

const maxRefundYuan = computed(() => centsToYuan(selectedCandidate.value?.paidAmount))

async function loadCandidates(eventId?: string) {
  candidates.value = []
  createForm.candidateId = ''
  createForm.amountYuan = 0
  if (!eventId) return
  candidatesLoading.value = true
  try {
    const all: refundv1_RefundCandidate[] = []
    let pageToken: string | undefined
    for (let i = 0; i < 20; i += 1) {
      const res = await services.refund.ListRefundCandidates({
        eventId,
        keyword: undefined,
        pageSize: 100,
        pageToken,
      })
      all.push(...(res.candidates ?? []))
      pageToken = res.nextPageToken
      if (!pageToken) break
    }
    candidates.value = all
  } finally {
    candidatesLoading.value = false
  }
}

function onCandidateChange() {
  createForm.amountYuan = maxRefundYuan.value
}

function openCreate() {
  createForm.eventId = undefined
  createForm.candidateId = ''
  createForm.reason = ''
  createForm.applicant = auth.currentUser?.name || auth.currentUser?.username || ''
  createForm.amountYuan = 0
  candidates.value = []
  createOpen.value = true
}

async function createTicket() {
  const candidate = selectedCandidate.value
  if (!createForm.eventId || !candidate?.orderId) {
    message.warning('请选择赛事和已支付的选手')
    return
  }
  if (!createForm.reason.trim()) {
    message.warning('请填写退款诉求')
    return
  }
  const amount = yuanToCents(createForm.amountYuan)
  if (amount <= 0) {
    message.warning('请填写退款金额')
    return
  }
  if (amount > Number(candidate.paidAmount ?? 0)) {
    message.warning(`退款金额不能超过实付金额 ${formatMoney(candidate.paidAmount)}`)
    return
  }
  await services.refund.CreateRefundTicket({
    orderId: candidate.orderId,
    reason: createForm.reason.trim(),
    applicant: createForm.applicant.trim() || undefined,
    amount,
  })
  message.success('退款工单已创建')
  createOpen.value = false
  await load()
}

// 同意退款
const approveOpen = ref(false)
const approveForm = reactive({ id: '', originalAmount: 0, amountYuan: 0, adjustReason: '' })

function openApprove(record: refundv1_RefundTicket) {
  if (!record.id) return
  approveForm.id = record.id
  approveForm.originalAmount = Number(record.amount ?? 0)
  approveForm.amountYuan = centsToYuan(record.amount)
  approveForm.adjustReason = ''
  approveOpen.value = true
}

async function approve() {
  const amount = yuanToCents(approveForm.amountYuan)
  if (amount <= 0) {
    message.warning('退款金额必须大于 0')
    return
  }
  if (amount !== approveForm.originalAmount && !approveForm.adjustReason.trim()) {
    message.warning('调整退款金额时必须填写调整原因')
    return
  }
  await services.refund.ApproveRefund({
    id: approveForm.id,
    amount,
    adjustReason: approveForm.adjustReason.trim(),
  })
  message.success('已同意退款')
  approveOpen.value = false
  await load()
}

// 驳回
const rejectOpen = ref(false)
const rejectForm = reactive({ id: '', rejectReason: '' })

function openReject(record: refundv1_RefundTicket) {
  if (!record.id) return
  rejectForm.id = record.id
  rejectForm.rejectReason = ''
  rejectOpen.value = true
}

async function reject() {
  if (!rejectForm.rejectReason.trim()) {
    message.warning('请填写驳回原因')
    return
  }
  await services.refund.RejectRefund({ id: rejectForm.id, rejectReason: rejectForm.rejectReason.trim() })
  message.success('已驳回')
  rejectOpen.value = false
  await load()
}

// 完成 / 失败
const completeOpen = ref(false)
const completeForm = reactive({ id: '', refundId: '' })

function openComplete(record: refundv1_RefundTicket) {
  if (!record.id) return
  completeForm.id = record.id
  completeForm.refundId = ''
  completeOpen.value = true
}

async function complete() {
  if (!completeForm.refundId.trim()) {
    message.warning('请填写微信退款单号')
    return
  }
  await services.refund.CompleteRefund({ id: completeForm.id, refundId: completeForm.refundId.trim() })
  message.success('已标记退款完成')
  completeOpen.value = false
  await load()
}

function fail(record: refundv1_RefundTicket) {
  if (!record.id) return
  Modal.confirm({
    title: '标记退款失败',
    content: '确认将该工单标记为退款失败吗？之后可再次同意退款重试。',
    okText: '确认',
    cancelText: '取消',
    onOk: async () => {
      await services.refund.FailRefund({ id: record.id as string, failReason: '' })
      message.success('已标记退款失败')
      await load()
    },
  })
}
</script>

<template>
  <div>
    <PageHeader title="退款工单" subtitle="客服登记退款诉求，管理员审核并处理退款。">
      <template #extra>
        <a-button type="primary" @click="openCreate">
          <template #icon><PlusOutlined /></template>
          登记退款工单
        </a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-input v-model:value="keyword" allow-clear placeholder="工单号（精确）" style="width: 220px" @press-enter="reload">
            <template #prefix><SearchOutlined /></template>
          </a-input>
          <a-select
            v-model:value="orderId"
            allow-clear
            show-search
            option-filter-prop="label"
            placeholder="订单"
            style="width: 260px"
            :options="orders.map((o) => ({ label: orderLabel(o), value: o.id }))"
          />
          <a-select v-model:value="status" allow-clear placeholder="状态" style="width: 140px" :options="toOptions(REFUND_STATUS_LABELS)" />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'amount'">{{ formatMoney(record.amount) }}</template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="colorOf(REFUND_STATUS_COLORS, record.status)">{{ labelOf(REFUND_STATUS_LABELS, record.status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'createdAt'">{{ formatTime(record.createdAt) }}</template>
            <template v-else-if="column.key === 'reason'">
              <span class="ellipsis">{{ record.reason }}</span>
            </template>
            <template v-else-if="column.key === 'action'">
              <a-space :size="4" wrap>
                <template v-if="auth.isAdmin">
                  <a-button v-if="['pending', 'processing', 'refund_failed'].includes(record.status || '')" type="link" size="small" @click="openApprove(record)">同意</a-button>
                  <a-button v-if="['pending', 'processing', 'refund_failed'].includes(record.status || '')" type="link" size="small" danger @click="openReject(record)">驳回</a-button>
                  <a-button v-if="record.status === 'approved'" type="link" size="small" @click="openComplete(record)">完成退款</a-button>
                  <a-button v-if="record.status === 'approved'" type="link" size="small" danger @click="fail(record)">标记失败</a-button>
                </template>
                <span v-if="!auth.isAdmin" class="muted">只读</span>
              </a-space>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-modal v-model:open="createOpen" title="登记退款工单" width="620" @ok="createTicket">
      <a-form layout="vertical">
        <a-form-item label="赛事" required>
          <a-select
            v-model:value="createForm.eventId"
            show-search
            option-filter-prop="label"
            placeholder="请选择赛事"
            :options="events.map((e) => ({ label: e.name, value: e.id }))"
            @change="(v: string) => loadCandidates(v)"
          />
        </a-form-item>
        <a-form-item label="已支付选手" required>
          <a-select
            v-model:value="createForm.candidateId"
            show-search
            option-filter-prop="label"
            :disabled="!createForm.eventId"
            :loading="candidatesLoading"
            :options="candidateOptions"
            :placeholder="createForm.eventId ? (candidatesLoading ? '加载中...' : candidateOptions.length ? '请选择已支付的选手' : '该赛事暂无可退款选手') : '请先选择赛事'"
            @change="onCandidateChange"
          />
        </a-form-item>
        <template v-if="selectedCandidate">
          <div class="detail-grid" style="margin-bottom: 16px">
            <div class="detail-item"><span class="label">选手</span><span class="value">{{ selectedCandidate.playerName }}（{{ selectedCandidate.playerNo }}）</span></div>
            <div class="detail-item"><span class="label">组别 / 舞种</span><span class="value">{{ selectedCandidate.level }} · {{ labelOf(DANCE_TYPE_LABELS, selectedCandidate.danceType) }}</span></div>
            <div class="detail-item"><span class="label">订单号</span><span class="value mono">{{ selectedCandidate.orderNo }}</span></div>
            <div class="detail-item"><span class="label">实付金额</span><span class="value">{{ formatMoney(selectedCandidate.paidAmount) }}</span></div>
          </div>
        </template>
        <a-form-item :label="`退款金额（元，不得超过实付金额${selectedCandidate ? ' ' + formatMoney(selectedCandidate.paidAmount) : ''}）`" required>
          <a-input-number
            v-model:value="createForm.amountYuan"
            :min="0.01"
            :max="selectedCandidate ? maxRefundYuan : undefined"
            :precision="2"
            :disabled="!selectedCandidate"
            style="width: 100%"
          />
        </a-form-item>
        <a-form-item label="退款诉求" required>
          <a-textarea v-model:value="createForm.reason" :rows="3" placeholder="如：孩子伤病需退赛" />
        </a-form-item>
        <a-form-item label="申请人">
          <a-input v-model:value="createForm.applicant" placeholder="默认当前管理员" />
        </a-form-item>
        <div class="muted">退款成功后系统会自动将该选手的报名单退赛并释放组别名额；退款失败或驳回不会退赛。</div>
      </a-form>
    </a-modal>

    <a-modal v-model:open="approveOpen" title="同意退款" @ok="approve">
      <a-form layout="vertical">
        <a-form-item :label="`退款金额（元）· 原申请 ${formatMoney(approveForm.originalAmount)}`">
          <a-input-number v-model:value="approveForm.amountYuan" :min="0.01" :precision="2" style="width: 100%" />
        </a-form-item>
        <a-form-item label="调整原因（金额有变动时必填）">
          <a-textarea v-model:value="approveForm.adjustReason" :rows="2" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="completeOpen" title="完成退款" @ok="complete">
      <a-form layout="vertical">
        <a-form-item label="微信退款单号（refund_id）" required>
          <a-input v-model:value="completeForm.refundId" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="rejectOpen" title="驳回退款" :ok-button-props="{ danger: true }" ok-text="驳回" @ok="reject">
      <a-form layout="vertical">
        <a-form-item label="驳回原因" required>
          <a-textarea v-model:value="rejectForm.rejectReason" :rows="3" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>
