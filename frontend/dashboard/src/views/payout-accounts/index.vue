<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import {
  services,
  type institutionv1_Institution,
  type institutionv1_InstitutionPayoutAccount,
} from '../../services'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { formatTime } from '../../utils/format'
import { celEq, joinFilter } from '../../utils/filter'
import {
  PAYOUT_CHANNEL_LABELS,
  labelOf,
  toOptions,
} from '../../utils/labels'

const institutions = ref<institutionv1_Institution[]>([])
const institutionId = ref<string | undefined>()
const channel = ref<string | undefined>()
const status = ref<string | undefined>()
const verified = ref<string | undefined>()

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<institutionv1_InstitutionPayoutAccount>(
  async (pageToken) => {
    const res = await services.institutionPayoutAccount.ListInstitutionPayoutAccounts({
      pageSize: 20,
      pageToken,
      filter: joinFilter([
        celEq('institution_id', institutionId.value),
        celEq('channel', channel.value),
        celEq('status', status.value),
        verified.value ? `verified=${verified.value}` : '',
      ]),
      orderBy: 'created_at desc',
    })
    return { rows: res.accounts ?? [], nextPageToken: res.nextPageToken }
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
  { title: '机构', dataIndex: 'institutionId', key: 'institutionId' },
  { title: '渠道', dataIndex: 'channel', key: 'channel', width: 110 },
  { title: '收款信息', key: 'payee' },
  { title: '默认', dataIndex: 'isDefault', key: 'isDefault', width: 70 },
  { title: '核验', dataIndex: 'verified', key: 'verified', width: 90 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 80 },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt', width: 150 },
  { title: '操作', key: 'action', width: 120 },
]

function verify(record: institutionv1_InstitutionPayoutAccount, target: boolean) {
  if (!record.id) return
  Modal.confirm({
    title: target ? '核验通过收款账户' : '取消核验',
    content: target ? '确认该收款账户信息已核验无误？' : '确定取消该收款账户的核验状态吗？',
    okText: '确认',
    cancelText: '取消',
    okButtonProps: { danger: !target },
    onOk: async () => {
      await services.institutionPayoutAccount.VerifyInstitutionPayoutAccount({
        id: record.id as string,
        verified: target,
      })
      message.success(target ? '已核验' : '已取消核验')
      await load()
    },
  })
}
</script>

<template>
  <div>
    <PageHeader title="收款账户核验" subtitle="查询全部机构收款账户并执行后台核验。" />

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-select v-model:value="institutionId" allow-clear show-search option-filter-prop="label" placeholder="机构" style="width: 200px" :options="institutions.map((i) => ({ label: i.name, value: i.id }))" />
          <a-select v-model:value="channel" allow-clear placeholder="渠道" style="width: 130px" :options="toOptions(PAYOUT_CHANNEL_LABELS)" />
          <a-select v-model:value="status" allow-clear placeholder="状态" style="width: 110px" :options="toOptions({ active: '启用', disabled: '停用' })" />
          <a-select v-model:value="verified" allow-clear placeholder="核验状态" style="width: 120px" :options="[{ label: '已核验', value: 'true' }, { label: '未核验', value: 'false' }]" />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'institutionId'">{{ institutionName(record.institutionId) }}</template>
            <template v-else-if="column.key === 'channel'">{{ labelOf(PAYOUT_CHANNEL_LABELS, record.channel) }}</template>
            <template v-else-if="column.key === 'payee'">
              <template v-if="record.channel === 'wx_transfer'">
                微信：{{ record.payeeNameMasked || '-' }} / {{ record.wxOpenidMasked || '-' }} / {{ record.wxAppId || '-' }}
              </template>
              <template v-else>
                {{ record.bankName || '-' }} / {{ record.bankAccountMasked || '-' }} / {{ record.bankHolderMasked || '-' }}
              </template>
            </template>
            <template v-else-if="column.key === 'isDefault'">
              <a-tag v-if="record.isDefault" color="purple">默认</a-tag>
              <span v-else>-</span>
            </template>
            <template v-else-if="column.key === 'verified'">
              <a-tag :color="record.verified ? 'success' : 'warning'">{{ record.verified ? '已核验' : '未核验' }}</a-tag>
            </template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="record.status === 'active' ? 'success' : 'default'">{{ record.status === 'active' ? '启用' : '停用' }}</a-tag>
            </template>
            <template v-else-if="column.key === 'createdAt'">{{ formatTime(record.createdAt) }}</template>
            <template v-else-if="column.key === 'action'">
              <a-button v-if="!record.verified" type="link" size="small" @click="verify(record, true)">核验通过</a-button>
              <a-button v-else type="link" size="small" danger @click="verify(record, false)">取消核验</a-button>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>
  </div>
</template>
