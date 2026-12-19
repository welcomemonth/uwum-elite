<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { message } from 'ant-design-vue'
import { services, type eventv1_Event, type materialv1_MissingMaterialItem, type materialv1_MaterialSnapshot, type materialv1_MaterialContact } from '../../services'
import { useAuthStore } from '../../stores/auth'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { downloadFile } from '../../services/request'
import { formatTime } from '../../utils/format'
import {
  DANCE_TYPE_LABELS,
  GROUP_LEVELS,
  MISSING_ITEM_LABELS,
  labelOf,
  toOptions,
} from '../../utils/labels'

const auth = useAuthStore()
const events = ref<eventv1_Event[]>([])
const eventId = ref<string | undefined>()
const level = ref<string | undefined>()
const danceType = ref<string | undefined>()
const missingItem = ref<string | undefined>()
const deadlineState = ref<string | undefined>()
const exporting = ref(false)

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<materialv1_MissingMaterialItem>(
  async (pageToken) => {
    const res = await services.material.ListMissingMaterials({
      pageSize: 20,
      pageToken,
      eventId: eventId.value,
      level: level.value,
      danceType: danceType.value,
      missingItem: missingItem.value,
      deadlineState: deadlineState.value,
    })
    return { rows: res.items ?? [], nextPageToken: res.nextPageToken }
  },
)

async function loadEvents() {
  const res = await services.event.ListEvents({
    pageSize: 100,
    pageToken: undefined,
    filter: undefined,
    orderBy: 'created_at desc',
  })
  events.value = res.events ?? []
}

onMounted(async () => {
  await Promise.all([loadEvents(), load()])
})

const columns = [
  { title: '赛事', dataIndex: 'eventName', key: 'eventName' },
  { title: '选手', dataIndex: 'playerName', key: 'playerName', width: 100 },
  { title: '组别 / 舞种', key: 'group', width: 140 },
  { title: '联系电话', dataIndex: 'contactPhone', key: 'contactPhone', width: 130 },
  { title: '完成度', key: 'progress', width: 100 },
  { title: '缺失项', key: 'missing', width: 220 },
  { title: '截止时间', dataIndex: 'materialDeadline', key: 'materialDeadline', width: 140 },
  { title: '已联系', key: 'contacted', width: 100 },
  { title: '操作', key: 'action', width: 160 },
]

const contactOpen = ref(false)
const contactForm = reactive({ registrationId: '', name: '', note: '' })

function openContact(record: materialv1_MissingMaterialItem) {
  contactForm.registrationId = record.registrationId || ''
  contactForm.name = record.playerName || ''
  contactForm.note = ''
  contactOpen.value = true
}

async function submitContact() {
  await services.material.ContactRegistrationMaterial({
    registrationId: contactForm.registrationId,
    note: contactForm.note.trim(),
  })
  message.success('已登记联系记录')
  contactOpen.value = false
  await load()
}

// 资料详情抽屉
const drawerOpen = ref(false)
const snapshot = ref<materialv1_MaterialSnapshot | undefined>()
const contacts = ref<materialv1_MaterialContact[]>([])
const drawerLoading = ref(false)
const editText = reactive({
  programName: '',
  teacherName: '',
  contactPhone: '',
  expressAddress: '',
  workIntro: '',
  specialReq: '',
})

async function openDetail(record: materialv1_MissingMaterialItem) {
  if (!record.registrationId) return
  drawerOpen.value = true
  drawerLoading.value = true
  snapshot.value = undefined
  contacts.value = []
  try {
    const [snap, contactSet] = await Promise.all([
      services.material.GetRegistrationMaterials({ registrationId: record.registrationId }),
      services.material.ListMaterialContacts({ registrationId: record.registrationId }),
    ])
    snapshot.value = snap
    contacts.value = contactSet.contacts ?? []
    editText.programName = snap.programName || ''
    editText.teacherName = snap.teacherName || ''
    editText.contactPhone = snap.contactPhone || ''
    editText.expressAddress = snap.expressAddress || ''
    editText.workIntro = snap.workIntro || ''
    editText.specialReq = snap.specialReq || ''
  } finally {
    drawerLoading.value = false
  }
}

async function saveText() {
  if (!snapshot.value?.registrationId) return
  const updated = await services.material.UpdateRegistrationMaterials({
    registrationId: snapshot.value.registrationId,
    programName: editText.programName,
    teacherName: editText.teacherName,
    contactPhone: editText.contactPhone,
    expressAddress: editText.expressAddress,
    workIntro: editText.workIntro,
    specialReq: editText.specialReq,
  })
  snapshot.value = updated
  message.success('资料文本已保存')
  await load()
}

async function exportMissing() {
  exporting.value = true
  try {
    const params = new URLSearchParams()
    if (eventId.value) params.set('event_id', eventId.value)
    if (level.value) params.set('level', level.value)
    if (danceType.value) params.set('dance_type', danceType.value)
    if (missingItem.value) params.set('missing_item', missingItem.value)
    if (deadlineState.value) params.set('deadline_state', deadlineState.value)
    const qs = params.toString()
    await downloadFile(`v1/materials/missing/export${qs ? `?${qs}` : ''}`, 'missing-materials.xlsx')
    message.success('导出已开始')
  } finally {
    exporting.value = false
  }
}
</script>

<template>
  <div>
    <PageHeader title="资料催收" subtitle="查看未传齐资料的报名名单并登记催收联系记录。">
      <template #extra>
        <a-button v-if="auth.isAdmin" :loading="exporting" @click="exportMissing">导出催收名单</a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-select
            v-model:value="eventId"
            allow-clear
            show-search
            option-filter-prop="label"
            placeholder="赛事"
            style="width: 200px"
            :options="events.map((e) => ({ label: e.name, value: e.id }))"
          />
          <a-select v-model:value="level" allow-clear placeholder="组别" style="width: 100px" :options="GROUP_LEVELS.map((v) => ({ label: v, value: v }))" />
          <a-select v-model:value="danceType" allow-clear placeholder="舞种" style="width: 120px" :options="toOptions(DANCE_TYPE_LABELS)" />
          <a-select v-model:value="missingItem" allow-clear placeholder="缺失项" style="width: 130px" :options="toOptions(MISSING_ITEM_LABELS)" />
          <a-select
            v-model:value="deadlineState"
            allow-clear
            placeholder="截止状态"
            style="width: 120px"
            :options="[{ label: '未截止', value: 'open' }, { label: '已截止', value: 'closed' }]"
          />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="registrationId">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'group'">{{ record.level }} · {{ labelOf(DANCE_TYPE_LABELS, record.danceType) }}</template>
            <template v-else-if="column.key === 'progress'">{{ record.completed }}/{{ record.total }}</template>
            <template v-else-if="column.key === 'missing'">
              <a-space wrap :size="2">
                <a-tag v-for="item in record.missingItems || []" :key="item">{{ labelOf(MISSING_ITEM_LABELS, item) }}</a-tag>
              </a-space>
            </template>
            <template v-else-if="column.key === 'materialDeadline'">{{ formatTime(record.materialDeadline) }}</template>
            <template v-else-if="column.key === 'contacted'">
              <a-tag :color="record.contacted ? 'success' : 'default'">{{ record.contacted ? '已联系' : '未联系' }}</a-tag>
            </template>
            <template v-else-if="column.key === 'action'">
              <a-space :size="4">
                <a-button type="link" size="small" @click="openDetail(record)">查看资料</a-button>
                <a-button type="link" size="small" @click="openContact(record)">标记已联系</a-button>
              </a-space>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-modal v-model:open="contactOpen" :title="`标记已联系 · ${contactForm.name}`" @ok="submitContact">
      <a-form layout="vertical">
        <a-form-item label="催收备注">
          <a-textarea v-model:value="contactForm.note" :rows="3" placeholder="联系结果、沟通记录等（≤200 字）" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-drawer v-model:open="drawerOpen" title="报名资料" width="640">
      <a-spin :spinning="drawerLoading">
        <template v-if="snapshot">
          <div class="detail-grid">
            <div class="detail-item"><span class="label">报名 ID</span><span class="value mono">{{ snapshot.registrationId }}</span></div>
            <div class="detail-item"><span class="label">完成度</span><span class="value">{{ snapshot.materialStatus?.completed }}/{{ snapshot.materialStatus?.total }}</span></div>
            <div class="detail-item"><span class="label">资料截止</span><span class="value">{{ formatTime(snapshot.materialDeadline) }} {{ snapshot.readonly ? '（已截止只读）' : '' }}</span></div>
            <div class="detail-item"><span class="label">最近更新</span><span class="value">{{ formatTime(snapshot.updatedAt) }}</span></div>
            <div class="detail-item">
              <span class="label">证件照</span>
              <span class="value">
                <a v-if="snapshot.photo?.url" :href="snapshot.photo.url" target="_blank" rel="noreferrer">查看证件照</a>
                <span v-else>-</span>
              </span>
            </div>
            <div class="detail-item">
              <span class="label">舞蹈音频</span>
              <span class="value">
                <a v-if="snapshot.audio?.url" :href="snapshot.audio.url" target="_blank" rel="noreferrer">下载 / 试听音频</a>
                <span v-else>-</span>
              </span>
            </div>
          </div>

          <div class="section-title">文本资料</div>
          <a-form v-if="auth.isAdmin && !snapshot.readonly" layout="vertical">
            <a-row :gutter="12">
              <a-col :span="12"><a-form-item label="节目名称"><a-input v-model:value="editText.programName" /></a-form-item></a-col>
              <a-col :span="12"><a-form-item label="指导老师"><a-input v-model:value="editText.teacherName" /></a-form-item></a-col>
              <a-col :span="12"><a-form-item label="联系电话"><a-input v-model:value="editText.contactPhone" /></a-form-item></a-col>
              <a-col :span="12"><a-form-item label="邮寄地址"><a-input v-model:value="editText.expressAddress" /></a-form-item></a-col>
              <a-col :span="24"><a-form-item label="作品简介"><a-textarea v-model:value="editText.workIntro" :rows="2" /></a-form-item></a-col>
              <a-col :span="24"><a-form-item label="特殊要求"><a-textarea v-model:value="editText.specialReq" :rows="2" /></a-form-item></a-col>
            </a-row>
            <a-button type="primary" @click="saveText">保存文本资料</a-button>
          </a-form>
          <div v-else class="detail-grid">
            <div class="detail-item"><span class="label">节目名称</span><span class="value">{{ snapshot.programName || '-' }}</span></div>
            <div class="detail-item"><span class="label">指导老师</span><span class="value">{{ snapshot.teacherName || '-' }}</span></div>
            <div class="detail-item"><span class="label">联系电话</span><span class="value">{{ snapshot.contactPhone || '-' }}</span></div>
            <div class="detail-item"><span class="label">邮寄地址</span><span class="value">{{ snapshot.expressAddress || '-' }}</span></div>
            <div class="detail-item"><span class="label">作品简介</span><span class="value">{{ snapshot.workIntro || '-' }}</span></div>
            <div class="detail-item"><span class="label">特殊要求</span><span class="value">{{ snapshot.specialReq || '-' }}</span></div>
          </div>

          <div class="section-title">催收记录</div>
          <a-empty v-if="!contacts.length" description="暂无联系记录" />
          <a-list v-else size="small" :data-source="contacts">
            <template #renderItem="{ item }">
              <a-list-item>
                <div>
                  <div>{{ item.note || '（无备注）' }}</div>
                  <div class="muted">{{ formatTime(item.createdAt) }}</div>
                </div>
              </a-list-item>
            </template>
          </a-list>
        </template>
      </a-spin>
    </a-drawer>
  </div>
</template>
