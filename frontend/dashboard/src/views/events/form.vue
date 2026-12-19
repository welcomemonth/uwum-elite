<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { message } from 'ant-design-vue'
import dayjs, { type Dayjs } from 'dayjs'
import { services, type eventv1_Event, type seasonv1_Season } from '../../services'
import PageHeader from '../../components/PageHeader.vue'
import { centsToYuan, yuanToCents } from '../../utils/format'
import { EVENT_LEVEL_LABELS, toOptions } from '../../utils/labels'

const route = useRoute()
const router = useRouter()
const editId = route.params.id as string | undefined
const copyFrom = route.query.copyFrom as string | undefined
const isEdit = Boolean(editId)
const saving = ref(false)
const loading = ref(false)
const seasons = ref<seasonv1_Season[]>([])
const original = ref<eventv1_Event | undefined>()

type FormState = {
  name: string
  seasonId?: string
  level: string
  city: string
  venue: string
  eventDate?: Dayjs
  feeYuan: number
  coverPath: string
  regStartAt?: Dayjs
  regEndAt?: Dayjs
  lotteryAt?: Dayjs
  materialCheckAt?: Dayjs
  startAt?: Dayjs
  refundPolicy: string
  workDurationLimit: string
  processDesc: string
  honorDesc: string
  excludeFromPrize: boolean
  scoreRules: string
  prizeRules: string
}

const form = reactive<FormState>({
  name: '',
  seasonId: undefined,
  level: 'grade_a',
  city: '',
  venue: '',
  eventDate: undefined,
  feeYuan: 0,
  coverPath: '',
  regStartAt: undefined,
  regEndAt: undefined,
  lotteryAt: undefined,
  materialCheckAt: undefined,
  startAt: undefined,
  refundPolicy: '',
  workDurationLimit: '',
  processDesc: '',
  honorDesc: '',
  excludeFromPrize: false,
  scoreRules: '',
  prizeRules: '',
})

function fillForm(e: eventv1_Event) {
  original.value = e
  form.name = e.name || ''
  form.seasonId = e.seasonId
  form.level = e.level || 'grade_a'
  form.city = e.city || ''
  form.venue = e.venue || ''
  form.eventDate = e.eventDate ? dayjs(e.eventDate) : undefined
  form.feeYuan = centsToYuan(e.fee)
  form.coverPath = e.coverPath || ''
  form.regStartAt = e.regStartAt ? dayjs(e.regStartAt) : undefined
  form.regEndAt = e.regEndAt ? dayjs(e.regEndAt) : undefined
  form.lotteryAt = e.lotteryAt ? dayjs(e.lotteryAt) : undefined
  form.materialCheckAt = e.materialCheckAt ? dayjs(e.materialCheckAt) : undefined
  form.startAt = e.startAt ? dayjs(e.startAt) : undefined
  form.refundPolicy = e.refundPolicy || ''
  form.workDurationLimit = e.workDurationLimit || ''
  form.processDesc = e.processDesc || ''
  form.honorDesc = e.honorDesc || ''
  form.excludeFromPrize = Boolean(e.excludeFromPrize)
  form.scoreRules = e.scoreRules || ''
  form.prizeRules = e.prizeRules || ''
}

function iso(value?: Dayjs) {
  return value ? value.format('YYYY-MM-DDTHH:mm:ssZ') : undefined
}

function buildEvent(): eventv1_Event {
  const base = original.value
  return {
    id: base?.id,
    seasonId: form.seasonId,
    name: form.name.trim(),
    level: form.level,
    city: form.city.trim(),
    venue: form.venue.trim(),
    eventDate: iso(form.eventDate),
    fee: yuanToCents(form.feeYuan),
    coverPath: form.coverPath.trim(),
    regStartAt: iso(form.regStartAt),
    regEndAt: iso(form.regEndAt),
    lotteryAt: iso(form.lotteryAt),
    materialCheckAt: iso(form.materialCheckAt),
    startAt: iso(form.startAt),
    status: base?.status,
    scoreRules: form.scoreRules,
    prizeRules: form.prizeRules,
    refundPolicy: form.refundPolicy,
    workDurationLimit: form.workDurationLimit,
    processDesc: form.processDesc,
    honorDesc: form.honorDesc,
    excludeFromPrize: form.excludeFromPrize,
    materialsCleanedAt: base?.materialsCleanedAt,
    createdAt: base?.createdAt,
    updatedAt: base?.updatedAt,
  }
}

async function load() {
  loading.value = true
  try {
    const seasonsRes = await services.season.ListSeasons({
      pageSize: 100,
      pageToken: undefined,
      filter: undefined,
      orderBy: 'start_date desc',
    })
    seasons.value = seasonsRes.seasons ?? []
    if (editId) {
      const event = await services.event.GetEvent({ id: editId })
      fillForm(event)
    } else if (copyFrom) {
      const event = await services.event.GetEvent({ id: copyFrom })
      fillForm(event)
      original.value = undefined
      form.name = `${event.name || ''}（副本）`
    }
  } finally {
    loading.value = false
  }
}

async function submit() {
  const e = buildEvent()
  if (!e.seasonId) {
    message.warning('请选择赛季')
    return
  }
  saving.value = true
  try {
    if (editId) {
      await services.event.UpdateEvent({ id: editId, event: e, updateMask: undefined })
      message.success('保存成功')
      router.push(`/events/${editId}`)
    } else {
      const created = await services.event.CreateEvent({ event: e })
      message.success('创建成功')
      router.push(created.id ? `/events/${created.id}` : '/events')
    }
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>

<template>
  <div>
    <PageHeader :title="isEdit ? '编辑赛事' : '新建赛事'" subtitle="填写赛事信息与时间线，保存后可发布。">
      <template #extra>
        <a-button @click="router.back()">返回</a-button>
      </template>
    </PageHeader>

    <a-card class="page-card" :loading="loading">
      <a-form :model="form" layout="vertical">
        <div class="section-title">基本信息</div>
        <a-row :gutter="16">
          <a-col :xs="24" :md="12">
            <a-form-item label="赛事名称" required>
              <a-input v-model:value="form.name" placeholder="请输入赛事名称" />
            </a-form-item>
          </a-col>
          <a-col :xs="24" :md="6">
            <a-form-item label="所属赛季" required>
              <a-select
                v-model:value="form.seasonId"
                placeholder="请选择赛季"
                :options="seasons.map((s) => ({ label: s.name, value: s.id }))"
              />
            </a-form-item>
          </a-col>
          <a-col :xs="24" :md="6">
            <a-form-item label="级别" required>
              <a-select v-model:value="form.level" :options="toOptions(EVENT_LEVEL_LABELS)" />
            </a-form-item>
          </a-col>
          <a-col :xs="24" :md="8">
            <a-form-item label="举办城市">
              <a-input v-model:value="form.city" />
            </a-form-item>
          </a-col>
          <a-col :xs="24" :md="8">
            <a-form-item label="比赛地点">
              <a-input v-model:value="form.venue" />
            </a-form-item>
          </a-col>
          <a-col :xs="24" :md="4">
            <a-form-item label="比赛日期" required>
              <a-date-picker v-model:value="form.eventDate" style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :xs="24" :md="4">
            <a-form-item label="报名费（元）">
              <a-input-number v-model:value="form.feeYuan" :min="0" :precision="2" style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :xs="24" :md="12">
            <a-form-item label="封面图路径">
              <a-input v-model:value="form.coverPath" placeholder="如 /static/...（选填）" />
            </a-form-item>
          </a-col>
        </a-row>

        <div class="section-title">赛事时间线</div>
        <a-row :gutter="16">
          <a-col :xs="24" :md="8" :xl="4">
            <a-form-item label="报名开始">
              <a-date-picker v-model:value="form.regStartAt" show-time style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :xs="24" :md="8" :xl="5">
            <a-form-item label="报名截止">
              <a-date-picker v-model:value="form.regEndAt" show-time style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :xs="24" :md="8" :xl="4">
            <a-form-item label="抽签时间">
              <a-date-picker v-model:value="form.lotteryAt" show-time style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :xs="24" :md="8" :xl="5">
            <a-form-item label="核对音频时间">
              <a-date-picker v-model:value="form.materialCheckAt" show-time style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :xs="24" :md="8" :xl="6">
            <a-form-item label="开始比赛">
              <a-date-picker v-model:value="form.startAt" show-time style="width: 100%" />
            </a-form-item>
          </a-col>
        </a-row>

        <div class="section-title">规则与说明</div>
        <a-row :gutter="16">
          <a-col :xs="24" :md="12">
            <a-form-item label="退费政策">
              <a-textarea v-model:value="form.refundPolicy" :rows="2" />
            </a-form-item>
          </a-col>
          <a-col :xs="24" :md="12">
            <a-form-item label="作品时长要求">
              <a-input v-model:value="form.workDurationLimit" placeholder="如 ≤3 分钟" />
            </a-form-item>
          </a-col>
          <a-col :xs="24" :md="12">
            <a-form-item label="比赛流程说明">
              <a-textarea v-model:value="form.processDesc" :rows="2" />
            </a-form-item>
          </a-col>
          <a-col :xs="24" :md="12">
            <a-form-item label="荣誉与奖金说明">
              <a-textarea v-model:value="form.honorDesc" :rows="2" />
            </a-form-item>
          </a-col>
          <a-col :xs="24" :md="8">
            <a-form-item label="不参与自动奖金核算">
              <a-switch v-model:checked="form.excludeFromPrize" />
            </a-form-item>
          </a-col>
        </a-row>

        <a-collapse ghost>
          <a-collapse-panel key="rules" header="高级：积分 / 奖金规则 JSON（选填）">
            <a-form-item label="积分规则 scoreRules">
              <a-textarea v-model:value="form.scoreRules" :rows="3" class="mono" />
            </a-form-item>
            <a-form-item label="奖金规则 prizeRules">
              <a-textarea v-model:value="form.prizeRules" :rows="3" class="mono" />
            </a-form-item>
          </a-collapse-panel>
        </a-collapse>

        <a-space style="margin-top: 16px">
          <a-button type="primary" :loading="saving" @click="submit">{{ isEdit ? '保存修改' : '保存草稿' }}</a-button>
          <a-button @click="router.back()">取消</a-button>
        </a-space>
      </a-form>
    </a-card>
  </div>
</template>
