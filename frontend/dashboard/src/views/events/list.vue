<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { Modal, message } from 'ant-design-vue'
import { PlusOutlined, SearchOutlined } from '@ant-design/icons-vue'
import { services, type eventv1_Event } from '../../services'
import { useAuthStore } from '../../stores/auth'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { formatDate, formatMoney } from '../../utils/format'
import { celEq, celKeyword, joinFilter } from '../../utils/filter'
import {
  EVENT_LEVEL_LABELS,
  EVENT_STATUS_COLORS,
  EVENT_STATUS_LABELS,
  colorOf,
  labelOf,
  toOptions,
} from '../../utils/labels'

const router = useRouter()
const auth = useAuthStore()

const keyword = ref('')
const status = ref<string | undefined>()
const level = ref<string | undefined>()

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<eventv1_Event>(
  async (pageToken) => {
    const filter = joinFilter([
      celKeyword(['name', 'city'], keyword.value),
      celEq('status', status.value),
      celEq('level', level.value),
    ])
    const res = await services.event.ListEvents({
      pageSize: 20,
      pageToken,
      filter,
      orderBy: 'created_at desc',
    })
    return { rows: res.events ?? [], nextPageToken: res.nextPageToken }
  },
)

onMounted(load)

const columns = [
  { title: '赛事名称', dataIndex: 'name', key: 'name' },
  { title: '级别', dataIndex: 'level', key: 'level', width: 110 },
  { title: '城市', dataIndex: 'city', key: 'city', width: 100 },
  { title: '比赛日期', dataIndex: 'eventDate', key: 'eventDate', width: 120 },
  { title: '报名费', dataIndex: 'fee', key: 'fee', width: 100 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 110 },
  { title: '操作', key: 'action', width: 300 },
]

async function publish(record: eventv1_Event) {
  if (!record.id) return
  Modal.confirm({
    title: '发布赛事',
    content: `发布「${record.name}」后小程序端立即可见，是否继续？`,
    okText: '发布',
    cancelText: '取消',
    onOk: async () => {
      await services.event.PublishEvent({ id: record.id })
      message.success('已发布')
      await load()
    },
  })
}

async function offline(record: eventv1_Event) {
  if (!record.id) return
  Modal.confirm({
    title: '下架赛事',
    content: `下架「${record.name}」后小程序端立即不可见、不可报名，已支付报名不受影响。`,
    okText: '下架',
    cancelText: '取消',
    okButtonProps: { danger: true },
    onOk: async () => {
      await services.event.OfflineEvent({ id: record.id })
      message.success('已下架')
      await load()
    },
  })
}

async function remove(record: eventv1_Event) {
  if (!record.id) return
  Modal.confirm({
    title: '删除赛事',
    content: `确定删除「${record.name}」吗？该操作不可恢复。`,
    okText: '删除',
    cancelText: '取消',
    okButtonProps: { danger: true },
    onOk: async () => {
      await services.event.DeleteEvent({ id: record.id as string })
      message.success('删除成功')
      await load()
    },
  })
}

const canEdit = (record: eventv1_Event) => ['draft', 'unpublished'].includes(record.status || '')
const canPublish = (record: eventv1_Event) => ['draft', 'unpublished'].includes(record.status || '')
const canOffline = (record: eventv1_Event) => ['registering', 'reg_closed'].includes(record.status || '')
</script>

<template>
  <div>
    <PageHeader title="赛事列表" subtitle="创建、发布、编辑与下架赛事。">
      <template #extra>
        <a-button v-if="auth.isAdmin" type="primary" @click="router.push('/events/create')">
          <template #icon><PlusOutlined /></template>
          新建赛事
        </a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-input
            v-model:value="keyword"
            allow-clear
            placeholder="赛事名称 / 城市"
            style="width: 220px"
            @press-enter="reload"
          >
            <template #prefix><SearchOutlined /></template>
          </a-input>
          <a-select
            v-model:value="status"
            allow-clear
            placeholder="状态"
            style="width: 140px"
            :options="toOptions(EVENT_STATUS_LABELS)"
          />
          <a-select
            v-model:value="level"
            allow-clear
            placeholder="级别"
            style="width: 140px"
            :options="toOptions(EVENT_LEVEL_LABELS)"
          />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table
          :columns="columns"
          :data-source="rows"
          :loading="loading"
          :pagination="false"
          row-key="id"
          size="middle"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'name'">
              <RouterLink :to="`/events/${record.id}`">{{ record.name }}</RouterLink>
            </template>
            <template v-else-if="column.key === 'level'">
              <a-tag>{{ labelOf(EVENT_LEVEL_LABELS, record.level) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'eventDate'">{{ formatDate(record.eventDate) }}</template>
            <template v-else-if="column.key === 'fee'">{{ formatMoney(record.fee) }}</template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="colorOf(EVENT_STATUS_COLORS, record.status)">
                {{ labelOf(EVENT_STATUS_LABELS, record.status) }}
              </a-tag>
            </template>
            <template v-else-if="column.key === 'action'">
              <a-space wrap :size="4">
                <a-button type="link" size="small" @click="router.push(`/events/${record.id}`)">详情</a-button>
                <template v-if="auth.isAdmin">
                  <a-button v-if="canEdit(record)" type="link" size="small" @click="router.push(`/events/edit/${record.id}`)">编辑</a-button>
                  <a-button v-if="canPublish(record)" type="link" size="small" @click="publish(record)">发布</a-button>
                  <a-button v-if="canOffline(record)" type="link" size="small" danger @click="offline(record)">下架</a-button>
                  <a-button type="link" size="small" @click="router.push({ path: '/events/create', query: { copyFrom: record.id } })">复制新建</a-button>
                  <a-button v-if="canEdit(record)" type="link" size="small" danger @click="remove(record)">删除</a-button>
                </template>
              </a-space>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>
  </div>
</template>
