<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import { SearchOutlined } from '@ant-design/icons-vue'
import {
  services,
  type userv1_User,
  type userv1_UserDetail,
} from '../../services'
import { useAuthStore } from '../../stores/auth'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { formatTime } from '../../utils/format'
import {
  USER_STATUS_COLORS,
  USER_STATUS_LABELS,
  colorOf,
  labelOf,
  toOptions,
} from '../../utils/labels'

const auth = useAuthStore()
const keyword = ref('')
const status = ref<string | undefined>()

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<userv1_User>(
  async (pageToken) => {
    const res = await services.user.ListUsers({
      pageSize: 20,
      pageToken,
      keyword: keyword.value.trim(),
      status: status.value,
    })
    return { rows: res.users ?? [], nextPageToken: res.nextPageToken }
  },
)

onMounted(load)

const columns = [
  { title: '用户 ID', dataIndex: 'id', key: 'id' },
  { title: '昵称', dataIndex: 'nickname', key: 'nickname', width: 130 },
  { title: '手机号', dataIndex: 'phoneMasked', key: 'phoneMasked', width: 130 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 90 },
  { title: '报名次数', dataIndex: 'registrationCount', key: 'registrationCount', width: 90 },
  { title: '最近登录', dataIndex: 'lastLoginAt', key: 'lastLoginAt', width: 150 },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt', width: 150 },
  { title: '操作', key: 'action', width: 220 },
]

async function toggleBlock(record: userv1_User) {
  if (!record.id) return
  const blocking = record.status !== 'blocked'
  Modal.confirm({
    title: blocking ? '封禁用户' : '解封用户',
    content: `确定${blocking ? '封禁' : '解封'}用户「${record.nickname || record.id}」吗？`,
    okText: '确认',
    cancelText: '取消',
    okButtonProps: { danger: blocking },
    onOk: async () => {
      if (blocking) await services.user.BlockUser({ id: record.id as string })
      else await services.user.UnblockUser({ id: record.id as string })
      message.success(blocking ? '已封禁' : '已解封')
      await load()
    },
  })
}

const phoneOpen = ref(false)
const phoneForm = reactive({ id: '', phone: '' })

function openPhone(record: userv1_User) {
  if (!record.id) return
  phoneForm.id = record.id
  phoneForm.phone = ''
  phoneOpen.value = true
}

async function savePhone() {
  await services.user.UpdateUserPhone({ id: phoneForm.id, phone: phoneForm.phone.trim() })
  message.success('手机号已更新')
  phoneOpen.value = false
  await load()
}

// 详情
const detailOpen = ref(false)
const detail = ref<userv1_UserDetail | undefined>()
const detailLoading = ref(false)

async function openDetail(record: userv1_User) {
  if (!record.id) return
  detailOpen.value = true
  detailLoading.value = true
  detail.value = undefined
  try {
    detail.value = await services.user.GetUser({ id: record.id })
  } finally {
    detailLoading.value = false
  }
}

const identityColumns = [
  { title: '端类型', dataIndex: 'appType', key: 'appType', width: 120 },
  { title: 'AppID', dataIndex: 'appId', key: 'appId' },
  { title: 'OpenID', dataIndex: 'openid', key: 'openid' },
  { title: 'UnionID', dataIndex: 'unionId', key: 'unionId' },
  { title: '昵称', dataIndex: 'nickname', key: 'nickname', width: 110 },
]
</script>

<template>
  <div>
    <PageHeader title="用户管理" subtitle="查看小程序用户、微信身份、封禁状态与绑定手机号。" />

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-input v-model:value="keyword" allow-clear placeholder="昵称 / 手机号" style="width: 220px" @press-enter="reload">
            <template #prefix><SearchOutlined /></template>
          </a-input>
          <a-select v-model:value="status" allow-clear placeholder="状态" style="width: 120px" :options="toOptions(USER_STATUS_LABELS)" />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'id'"><span class="mono">{{ record.id }}</span></template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="colorOf(USER_STATUS_COLORS, record.status)">{{ labelOf(USER_STATUS_LABELS, record.status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'lastLoginAt'">{{ formatTime(record.lastLoginAt) }}</template>
            <template v-else-if="column.key === 'createdAt'">{{ formatTime(record.createdAt) }}</template>
            <template v-else-if="column.key === 'action'">
              <a-space :size="4">
                <a-button type="link" size="small" @click="openDetail(record)">详情</a-button>
                <template v-if="auth.isAdmin">
                  <a-button type="link" size="small" @click="openPhone(record)">改手机号</a-button>
                  <a-button type="link" size="small" :danger="record.status !== 'blocked'" @click="toggleBlock(record)">
                    {{ record.status === 'blocked' ? '解封' : '封禁' }}
                  </a-button>
                </template>
              </a-space>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-modal v-model:open="phoneOpen" title="修改绑定手机号" @ok="savePhone">
      <a-form layout="vertical">
        <a-form-item label="新手机号（留空表示解绑）">
          <a-input v-model:value="phoneForm.phone" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-drawer v-model:open="detailOpen" title="用户详情" width="760">
      <a-spin :spinning="detailLoading">
        <template v-if="detail?.user">
          <div class="detail-grid">
            <div class="detail-item"><span class="label">用户 ID</span><span class="value mono">{{ detail.user.id }}</span></div>
            <div class="detail-item"><span class="label">昵称</span><span class="value">{{ detail.user.nickname || '-' }}</span></div>
            <div class="detail-item"><span class="label">手机号</span><span class="value">{{ detail.user.phoneMasked || '-' }}</span></div>
            <div class="detail-item"><span class="label">状态</span><span class="value">{{ labelOf(USER_STATUS_LABELS, detail.user.status) }}</span></div>
            <div class="detail-item"><span class="label">UnionID</span><span class="value mono">{{ detail.user.unionId || '-' }}</span></div>
            <div class="detail-item"><span class="label">报名次数</span><span class="value">{{ detail.user.registrationCount ?? 0 }}</span></div>
            <div class="detail-item"><span class="label">最近登录</span><span class="value">{{ formatTime(detail.user.lastLoginAt) }}</span></div>
            <div class="detail-item"><span class="label">创建时间</span><span class="value">{{ formatTime(detail.user.createdAt) }}</span></div>
          </div>
          <div class="section-title">微信身份</div>
          <a-table :columns="identityColumns" :data-source="detail.identities ?? []" :pagination="false" row-key="id" size="small">
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'appType'">{{ record.appType === 'miniapp' ? '小程序' : record.appType === 'official_account' ? '公众号' : record.appType }}</template>
              <template v-else-if="['appId', 'openid', 'unionId'].includes(String(column.key))">
                <span class="mono">{{ record[column.key] || '-' }}</span>
              </template>
            </template>
          </a-table>
        </template>
      </a-spin>
    </a-drawer>
  </div>
</template>
