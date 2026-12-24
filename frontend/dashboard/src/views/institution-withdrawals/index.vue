<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import {
  services,
  type institutionv1_Institution,
  type institutionv1_InstitutionWithdrawal,
} from '../../services'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { formatMoney, formatTime } from '../../utils/format'
import {
  PAYOUT_CHANNEL_LABELS,
  WITHDRAWAL_STATUS_COLORS,
  WITHDRAWAL_STATUS_LABELS,
  colorOf,
  labelOf,
  toOptions,
} from '../../utils/labels'

const institutions = ref<institutionv1_Institution[]>([])
const institutionId = ref<string | undefined>()
const status = ref<string | undefined>()

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<institutionv1_InstitutionWithdrawal>(
  async (pageToken) => {
    const res = await services.institutionWithdrawal.ListInstitutionWithdrawals({
      pageSize: 20,
      pageToken,
      filter: undefined,
      orderBy: 'created_at desc',
      institutionId: institutionId.value,
      status: status.value,
    })
    return { rows: res.withdrawals ?? [], nextPageToken: res.nextPageToken }
  },
)

async function loadInstitutions() {
  const res = await services.institution.ListInstitutions({
    pageSize: 100,
    pageToken: undefined,
    filter: undefined,
    orderBy: 'name',
  })
  institutions.value = res.institutions ?? []
}

onMounted(async () => {
  await Promise.all([loadInstitutions(), load()])
})

const institutionName = (id?: string) => institutions.value.find((i) => i.id === id)?.name || id || '-'

const columns = [
  { title: '提现单号', dataIndex: 'withdrawalNo', key: 'withdrawalNo', width: 190 },
  { title: '机构', dataIndex: 'institutionId', key: 'institutionId' },
  { title: '申请金额', dataIndex: 'amount', key: 'amount', width: 110 },
  { title: '手续费', dataIndex: 'fee', key: 'fee', width: 90 },
  { title: '实际到账', dataIndex: 'actualAmount', key: 'actualAmount', width: 110 },
  { title: '渠道', dataIndex: 'payoutChannel', key: 'payoutChannel', width: 100 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 100 },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt', width: 150 },
  { title: '操作', key: 'action', width: 160 },
]

const detailOpen = ref(false)
const detail = ref<institutionv1_InstitutionWithdrawal | undefined>()

function openDetail(record: institutionv1_InstitutionWithdrawal) {
  detail.value = record
  detailOpen.value = true
}

function approve(record: institutionv1_InstitutionWithdrawal) {
  if (!record.id) return
  Modal.confirm({
    title: '通过提现申请',
    content: `确认通过「${institutionName(record.institutionId)}」的提现申请 ${record.withdrawalNo}（${formatMoney(record.amount)}）？通过后可在列表发起打款。`,
    okText: '通过',
    cancelText: '取消',
    onOk: async () => {
      await services.institutionWithdrawal.ApproveInstitutionWithdrawal({ id: record.id as string })
      message.success('已通过')
      await load()
    },
  })
}

const rejectOpen = ref(false)
const rejectForm = reactive({ id: '', reason: '' })

function openReject(record: institutionv1_InstitutionWithdrawal) {
  if (!record.id) return
  rejectForm.id = record.id
  rejectForm.reason = ''
  rejectOpen.value = true
}

async function reject() {
  if (!rejectForm.reason.trim()) {
    message.warning('请填写驳回原因')
    return
  }
  await services.institutionWithdrawal.RejectInstitutionWithdrawal({
    id: rejectForm.id,
    rejectReason: rejectForm.reason.trim(),
  })
  message.success('已驳回，冻结资金已解冻')
  rejectOpen.value = false
  await load()
}

function pay(record: institutionv1_InstitutionWithdrawal, retry = false) {
  if (!record.id) return
  const isWx = record.payoutChannel === 'wx_transfer'
  Modal.confirm({
    title: retry ? '重试打款' : '确认打款',
    content: isWx
      ? `确认向「${institutionName(record.institutionId)}」发起微信转账 ${formatMoney(record.actualAmount)}？`
      : `确认已完成对公线下打款 ${formatMoney(record.actualAmount)}？确认后提现单将标记为已到账。`,
    okText: retry ? '重试打款' : '确认打款',
    cancelText: '取消',
    onOk: async () => {
      const res = retry
        ? await services.institutionWithdrawal.RetryInstitutionWithdrawal({ id: record.id as string })
        : await services.institutionWithdrawal.PayInstitutionWithdrawal({ id: record.id as string })
      if (res.status === 'failed') {
        message.warning(`打款失败：${res.failReason || '请查看详情后在列表重试'}`)
      } else {
        message.success('打款成功')
      }
      if (detail.value?.id === res.id) detail.value = res
      await load()
    },
  })
}
</script>

<template>
  <div>
    <PageHeader title="提现审核" subtitle="审核机构提现申请并发起打款（微信商家转账或对公线下打款确认）。" />

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-select v-model:value="institutionId" allow-clear show-search option-filter-prop="label" placeholder="机构" style="width: 200px" :options="institutions.map((i) => ({ label: i.name, value: i.id }))" />
          <a-select v-model:value="status" allow-clear placeholder="状态" style="width: 130px" :options="toOptions(WITHDRAWAL_STATUS_LABELS)" />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table
          :columns="columns"
          :data-source="rows"
          :loading="loading"
          :pagination="false"
          row-key="id"
          :custom-row="(record: institutionv1_InstitutionWithdrawal) => ({ onClick: () => openDetail(record), style: { cursor: 'pointer' } })"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'withdrawalNo'"><span class="mono">{{ record.withdrawalNo }}</span></template>
            <template v-else-if="column.key === 'institutionId'">{{ institutionName(record.institutionId) }}</template>
            <template v-else-if="column.key === 'amount'">{{ formatMoney(record.amount) }}</template>
            <template v-else-if="column.key === 'fee'">{{ formatMoney(record.fee) }}</template>
            <template v-else-if="column.key === 'actualAmount'">{{ formatMoney(record.actualAmount) }}</template>
            <template v-else-if="column.key === 'payoutChannel'">{{ labelOf(PAYOUT_CHANNEL_LABELS, record.payoutChannel) }}</template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="colorOf(WITHDRAWAL_STATUS_COLORS, record.status)">{{ labelOf(WITHDRAWAL_STATUS_LABELS, record.status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'createdAt'">{{ formatTime(record.createdAt) }}</template>
            <template v-else-if="column.key === 'action'">
              <div @click.stop>
                <a-space v-if="record.status === 'pending'" :size="4">
                  <a-button type="link" size="small" @click="approve(record)">通过</a-button>
                  <a-button type="link" size="small" danger @click="openReject(record)">驳回</a-button>
                </a-space>
                <a-space v-else-if="record.status === 'approved'" :size="4">
                  <a-button type="link" size="small" @click="pay(record)">打款</a-button>
                </a-space>
                <a-space v-else-if="record.status === 'failed'" :size="4">
                  <a-button type="link" size="small" @click="pay(record, true)">重试打款</a-button>
                </a-space>
                <span v-else class="muted">-</span>
              </div>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-drawer v-model:open="detailOpen" title="提现详情" width="600">
      <div v-if="detail" class="detail-grid">
        <div class="detail-item"><span class="label">提现单号</span><span class="value mono">{{ detail.withdrawalNo }}</span></div>
        <div class="detail-item"><span class="label">状态</span><span class="value">{{ labelOf(WITHDRAWAL_STATUS_LABELS, detail.status) }}</span></div>
        <div class="detail-item"><span class="label">机构</span><span class="value">{{ institutionName(detail.institutionId) }}</span></div>
        <div class="detail-item"><span class="label">申请金额</span><span class="value">{{ formatMoney(detail.amount) }}</span></div>
        <div class="detail-item"><span class="label">手续费</span><span class="value">{{ formatMoney(detail.fee) }}</span></div>
        <div class="detail-item"><span class="label">实际到账</span><span class="value">{{ formatMoney(detail.actualAmount) }}</span></div>
        <div class="detail-item"><span class="label">收款渠道</span><span class="value">{{ labelOf(PAYOUT_CHANNEL_LABELS, detail.payoutChannel) }}</span></div>
        <div class="detail-item"><span class="label">收款人</span><span class="value">{{ detail.payoutNameMasked || '-' }}</span></div>
        <div class="detail-item"><span class="label">收款账号</span><span class="value mono">{{ detail.payoutOpenidMasked || '-' }}</span></div>
        <div class="detail-item"><span class="label">收款信息快照</span><span class="value mono">{{ detail.payoutInfo || '-' }}</span></div>
        <div class="detail-item"><span class="label">商户转账单号</span><span class="value mono">{{ detail.wxTransferNo || '-' }}</span></div>
        <div class="detail-item"><span class="label">微信转账单号</span><span class="value mono">{{ detail.wxTransferId || '-' }}</span></div>
        <div class="detail-item"><span class="label">尝试次数</span><span class="value">{{ detail.attempts ?? 0 }}</span></div>
        <div class="detail-item"><span class="label">驳回原因</span><span class="value">{{ detail.rejectReason || '-' }}</span></div>
        <div class="detail-item"><span class="label">失败原因</span><span class="value">{{ detail.failReason || detail.lastError || '-' }}</span></div>
        <div class="detail-item"><span class="label">备注</span><span class="value">{{ detail.remark || '-' }}</span></div>
        <div class="detail-item"><span class="label">创建时间</span><span class="value">{{ formatTime(detail.createdAt) }}</span></div>
        <div class="detail-item"><span class="label">审核时间</span><span class="value">{{ formatTime(detail.approvedAt) }}</span></div>
        <div class="detail-item"><span class="label">到账时间</span><span class="value">{{ formatTime(detail.paidAt) }}</span></div>
        <div class="detail-item"><span class="label">失败时间</span><span class="value">{{ formatTime(detail.failedAt) }}</span></div>
      </div>
    </a-drawer>

    <a-modal v-model:open="rejectOpen" title="驳回提现申请" :ok-button-props="{ danger: true }" ok-text="驳回" @ok="reject">
      <a-form layout="vertical">
        <a-form-item label="驳回原因" required>
          <a-textarea v-model:value="rejectForm.reason" :rows="3" placeholder="驳回后将解冻该笔提现冻结资金" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>
