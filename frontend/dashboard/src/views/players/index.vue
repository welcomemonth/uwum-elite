<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import { PlusOutlined, SearchOutlined } from '@ant-design/icons-vue'
import dayjs, { type Dayjs } from 'dayjs'
import { services, type playerv1_Player } from '../../services'
import { useAuthStore } from '../../stores/auth'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { formatDate, formatTime } from '../../utils/format'
import { celEq, celKeyword, joinFilter } from '../../utils/filter'
import { loadAllPlayers, playerLabel } from '../../utils/lookups'
import {
  GENDER_LABELS,
  PLAYER_ID_TYPE_LABELS,
  labelOf,
  toOptions,
} from '../../utils/labels'

const auth = useAuthStore()
const keyword = ref('')
const idType = ref<string | undefined>()
const gender = ref<string | undefined>()

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<playerv1_Player>(
  async (pageToken) => {
    const res = await services.player.ListPlayers({
      pageSize: 20,
      pageToken,
      filter: joinFilter([
        celKeyword(['name', 'player_no'], keyword.value),
        celEq('id_type', idType.value),
        celEq('gender', gender.value),
      ]),
      orderBy: 'created_at desc',
    })
    return { rows: res.players ?? [], nextPageToken: res.nextPageToken }
  },
)

onMounted(load)

const columns = [
  { title: '选手编号', dataIndex: 'playerNo', key: 'playerNo', width: 110 },
  { title: '姓名', dataIndex: 'name', key: 'name', width: 110 },
  { title: '证件类型', dataIndex: 'idType', key: 'idType', width: 110 },
  { title: '性别', dataIndex: 'gender', key: 'gender', width: 70 },
  { title: '出生日期', dataIndex: 'birthDate', key: 'birthDate', width: 110 },
  { title: '国籍/地区', dataIndex: 'nationality', key: 'nationality', width: 110 },
  { title: '状态', key: 'merged', width: 110 },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt', width: 150 },
  { title: '操作', key: 'action', width: 160 },
]

const modalOpen = ref(false)
const editing = ref<playerv1_Player | undefined>()
const form = reactive({
  name: '',
  idType: 'id_card',
  idCard: '',
  gender: undefined as string | undefined,
  birthDate: undefined as Dayjs | undefined,
  nationality: '',
  avatarPath: '',
})

function openCreate() {
  editing.value = undefined
  form.name = ''
  form.idType = 'id_card'
  form.idCard = ''
  form.gender = undefined
  form.birthDate = undefined
  form.nationality = ''
  form.avatarPath = ''
  modalOpen.value = true
}

function openEdit(record: playerv1_Player) {
  editing.value = record
  form.name = record.name || ''
  form.idType = record.idType || 'id_card'
  form.idCard = ''
  form.gender = record.gender || undefined
  form.birthDate = record.birthDate ? dayjs(record.birthDate) : undefined
  form.nationality = record.nationality || ''
  form.avatarPath = record.avatarPath || ''
  modalOpen.value = true
}

function isoDate(v?: Dayjs) {
  return v ? v.format('YYYY-MM-DDT00:00:00Z') : undefined
}

async function submit() {
  if (!form.name.trim()) {
    message.warning('请输入选手姓名')
    return
  }
  if (editing.value?.id) {
    const id = editing.value.id
    const updated = await services.player.UpdatePlayer({
      id,
      player: {
        ...editing.value,
        id,
        name: form.name.trim(),
        idType: form.idType,
        gender: form.gender,
        birthDate: isoDate(form.birthDate),
        nationality: form.nationality.trim() || undefined,
        avatarPath: form.avatarPath.trim() || undefined,
      },
      idCard: form.idCard.trim() || undefined,
      updateMask: undefined,
    })
    editing.value = updated
    message.success('更新成功')
  } else {
    await services.player.CreatePlayer({
      player: {
        id: undefined,
        playerNo: undefined,
        name: form.name.trim(),
        idType: form.idType,
        gender: form.gender,
        birthDate: isoDate(form.birthDate),
        nationality: form.nationality.trim() || undefined,
        avatarPath: form.avatarPath.trim() || undefined,
        mergedInto: undefined,
        createdAt: undefined,
        updatedAt: undefined,
      },
      idCard: form.idCard.trim(),
    })
    message.success('创建成功')
  }
  modalOpen.value = false
  await load()
}

const mergeOpen = ref(false)
const mergePlayers = ref<playerv1_Player[]>([])
const mergeLoading = ref(false)
const mergeForm = reactive({ sourceId: '', sourceName: '', targetId: undefined as string | undefined })

async function openMerge(record: playerv1_Player) {
  if (!record.id) return
  mergeForm.sourceId = record.id
  mergeForm.sourceName = record.name || record.playerNo || record.id
  mergeForm.targetId = undefined
  mergeOpen.value = true
  mergeLoading.value = true
  try {
    mergePlayers.value = (await loadAllPlayers()).filter((p) => p.id !== record.id && !p.mergedInto)
  } finally {
    mergeLoading.value = false
  }
}

async function merge() {
  if (!mergeForm.targetId) {
    message.warning('请选择目标选手')
    return
  }
  await services.player.MergePlayer({
    id: mergeForm.sourceId,
    targetPlayerId: mergeForm.targetId,
  })
  message.success('档案已合并')
  mergeOpen.value = false
  await load()
}

function confirmMerge(record: playerv1_Player) {
  Modal.confirm({
    title: '合并选手档案',
    content: `将「${record.name}」合并到目标档案后不可撤销，是否继续？`,
    okText: '下一步',
    cancelText: '取消',
    okButtonProps: { danger: true },
    onOk: () => openMerge(record),
  })
}
</script>

<template>
  <div>
    <PageHeader title="选手管理" subtitle="选手档案以证件号哈希聚合，证件号明文不落库、不展示。">
      <template #extra>
        <a-button v-if="auth.isAdmin" type="primary" @click="openCreate">
          <template #icon><PlusOutlined /></template>
          新建选手
        </a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-input v-model:value="keyword" allow-clear placeholder="姓名 / 选手编号" style="width: 220px" @press-enter="reload">
            <template #prefix><SearchOutlined /></template>
          </a-input>
          <a-select v-model:value="idType" allow-clear placeholder="证件类型" style="width: 130px" :options="toOptions(PLAYER_ID_TYPE_LABELS)" />
          <a-select v-model:value="gender" allow-clear placeholder="性别" style="width: 100px" :options="toOptions(GENDER_LABELS)" />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'playerNo'"><span class="mono">{{ record.playerNo }}</span></template>
            <template v-else-if="column.key === 'idType'">{{ labelOf(PLAYER_ID_TYPE_LABELS, record.idType) }}</template>
            <template v-else-if="column.key === 'gender'">{{ labelOf(GENDER_LABELS, record.gender) }}</template>
            <template v-else-if="column.key === 'birthDate'">{{ formatDate(record.birthDate) }}</template>
            <template v-else-if="column.key === 'merged'">
              <a-tag v-if="record.mergedInto" color="default">已合并</a-tag>
              <a-tag v-else color="success">正常</a-tag>
            </template>
            <template v-else-if="column.key === 'createdAt'">{{ formatTime(record.createdAt) }}</template>
            <template v-else-if="column.key === 'action'">
              <a-space v-if="auth.isAdmin && !record.mergedInto" :size="4">
                <a-button type="link" size="small" @click="openEdit(record)">编辑</a-button>
                <a-button type="link" size="small" @click="confirmMerge(record)">合并</a-button>
              </a-space>
              <span v-else class="muted">-</span>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-modal v-model:open="modalOpen" :title="editing ? '编辑选手' : '新建选手'" @ok="submit">
      <a-form layout="vertical">
        <a-form-item label="姓名" required><a-input v-model:value="form.name" /></a-form-item>
        <a-row :gutter="12">
          <a-col :span="12">
            <a-form-item label="证件类型" required>
              <a-select v-model:value="form.idType" :options="toOptions(PLAYER_ID_TYPE_LABELS)" />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item :label="editing ? '新证件号（留空不修改）' : '证件号'">
              <a-input v-model:value="form.idCard" />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item label="性别">
              <a-select v-model:value="form.gender" allow-clear :options="toOptions(GENDER_LABELS)" />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item label="出生日期">
              <a-date-picker v-model:value="form.birthDate" style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :span="12"><a-form-item label="国籍/地区"><a-input v-model:value="form.nationality" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="头像路径"><a-input v-model:value="form.avatarPath" /></a-form-item></a-col>
        </a-row>
      </a-form>
    </a-modal>

    <a-modal v-model:open="mergeOpen" title="合并选手档案" @ok="merge">
      <a-form layout="vertical">
        <a-form-item label="来源档案">
          <a-input :value="mergeForm.sourceName" disabled />
        </a-form-item>
        <a-form-item label="目标选手（合并到）" required>
          <a-select
            v-model:value="mergeForm.targetId"
            show-search
            option-filter-prop="label"
            :loading="mergeLoading"
            placeholder="搜索并选择目标选手"
            :options="mergePlayers.map((p) => ({ label: playerLabel(p), value: p.id }))"
          />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>
