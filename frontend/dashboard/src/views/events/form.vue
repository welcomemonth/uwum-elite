<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { message } from 'ant-design-vue'
import dayjs, { type Dayjs } from 'dayjs'
import { createEventGroup, services, type eventv1_Event, type seasonv1_Season } from '../../services'
import PageHeader from '../../components/PageHeader.vue'
import { centsToYuan, yuanToCents } from '../../utils/format'
import { DANCE_TYPE_LABELS, EVENT_LEVEL_LABELS, GROUP_LEVELS, labelOf, toOptions } from '../../utils/labels'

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
  scoreRules: string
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
  scoreRules: '',
})

// 新建赛事默认提供全部 级别 × 舞种 组合，名额必填，可删除不需要的组合后再补回
const DEFAULT_BIRTH_YEARS: Record<string, [number, number]> = {
  U11: [2016, 2018],
  U13: [2014, 2015],
  U15: [2012, 2013],
}
type GroupQuotaRow = {
  level: string
  danceType: string
  quota?: number
  birthYearFrom: number
  birthYearTo: number
}

function defaultGroupRows(): GroupQuotaRow[] {
  const rows: GroupQuotaRow[] = []
  for (const level of GROUP_LEVELS) {
    for (const danceType of ['classical', 'folk']) {
      const years = DEFAULT_BIRTH_YEARS[level] ?? [2014, 2015]
      rows.push({
        level,
        danceType,
        quota: undefined,
        birthYearFrom: years[0],
        birthYearTo: years[1],
      })
    }
  }
  return rows
}

const groupRows = ref<GroupQuotaRow[]>(defaultGroupRows())
const addGroupKey = ref<string | undefined>()

const addableGroupOptions = computed(() => {
  const existing = new Set(groupRows.value.map((g) => `${g.level}:${g.danceType}`))
  const options: Array<{ label: string; value: string }> = []
  for (const level of GROUP_LEVELS) {
    for (const danceType of ['classical', 'folk']) {
      const key = `${level}:${danceType}`
      if (!existing.has(key)) {
        options.push({
          label: `${level} · ${labelOf(DANCE_TYPE_LABELS, danceType)}`,
          value: key,
        })
      }
    }
  }
  return options
})

function addGroupRow(key?: string) {
  if (!key) return
  const [level, danceType] = key.split(':')
  const years = DEFAULT_BIRTH_YEARS[level] ?? [2014, 2015]
  groupRows.value.push({
    level,
    danceType,
    quota: undefined,
    birthYearFrom: years[0],
    birthYearTo: years[1],
  })
  addGroupKey.value = undefined
}

function removeGroupRow(index: number) {
  if (groupRows.value.length <= 1) {
    message.warning('至少保留一个组别组合')
    return
  }
  groupRows.value.splice(index, 1)
}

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
  form.scoreRules = e.scoreRules || ''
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
    refundPolicy: form.refundPolicy,
    workDurationLimit: form.workDurationLimit,
    processDesc: form.processDesc,
    honorDesc: form.honorDesc,
    // 隐藏字段沿用原值，避免编辑时无意清空历史配置；新建时保持默认
    excludeFromPrize: base?.excludeFromPrize,
    scoreRules: form.scoreRules,
    prizeRules: base?.prizeRules,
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
    } else {
      groupRows.value = defaultGroupRows()
      if (copyFrom) {
        const event = await services.event.GetEvent({ id: copyFrom })
        fillForm(event)
        original.value = undefined
        form.name = `${event.name || ''}（副本）`
        const groupRes = await services.eventGroup.ListEventGroups({ eventId: copyFrom })
        if (groupRes.groups?.length) {
          groupRows.value = groupRes.groups.map((g) => ({
            level: g.level || 'U11',
            danceType: g.danceType || 'classical',
            quota: g.quota || undefined,
            birthYearFrom: g.birthYearFrom || DEFAULT_BIRTH_YEARS[g.level || 'U11']?.[0] || 2016,
            birthYearTo: g.birthYearTo || DEFAULT_BIRTH_YEARS[g.level || 'U11']?.[1] || 2018,
          }))
        }
      }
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
  if (!editId) {
    if (!groupRows.value.length) {
      message.warning('请至少保留一个组别组合')
      return
    }
    for (const row of groupRows.value) {
      if (!Number.isInteger(row.quota) || (row.quota ?? 0) <= 0) {
        message.warning(`${row.level} · ${labelOf(DANCE_TYPE_LABELS, row.danceType)} 的报名名额必须为正整数`)
        return
      }
    }
  }
  saving.value = true
  try {
    if (editId) {
      await services.event.UpdateEvent({ id: editId, event: e, updateMask: undefined })
      message.success('保存成功')
      router.push(`/events/${editId}`)
    } else {
      const created = await services.event.CreateEvent({ event: e })
      if (created.id) {
        let failed = 0
        for (const row of groupRows.value) {
          try {
            await createEventGroup(created.id, {
              id: undefined,
              eventId: created.id,
              level: row.level,
              danceType: row.danceType,
              birthYearFrom: row.birthYearFrom,
              birthYearTo: row.birthYearTo,
              quota: row.quota ?? 0,
              taken: undefined,
              remaining: undefined,
              enabled: true,
              createdAt: undefined,
              updatedAt: undefined,
            })
          } catch {
            failed += 1
          }
        }
        if (failed > 0) {
          message.warning(`赛事已创建，但有 ${failed} 个组别保存失败，请在赛事详情中补充`)
        } else {
          message.success('创建成功')
        }
      } else {
        message.success('创建成功')
      }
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

        <template v-if="!isEdit">
          <div class="section-title">组别与报名名额</div>
          <div class="muted" style="margin-bottom: 12px">
            默认包含全部级别与舞种组合；请填写各组合报名名额，不需要的组合可删除（至少保留一个）。
          </div>
          <a-table
            :data-source="groupRows"
            :pagination="false"
            :row-key="(record: GroupQuotaRow) => record.level + '-' + record.danceType"
            size="small"
            style="margin-bottom: 12px"
          >
            <template #bodyCell="{ column, record, index }">
              <template v-if="column.key === 'level'">{{ record.level }}</template>
              <template v-else-if="column.key === 'danceType'">{{ labelOf(DANCE_TYPE_LABELS, record.danceType) }}</template>
              <template v-else-if="column.key === 'birth'">{{ record.birthYearFrom }}–{{ record.birthYearTo }}</template>
              <template v-else-if="column.key === 'quota'">
                <a-input-number
                  v-model:value="record.quota"
                  :min="1"
                  :precision="0"
                  style="width: 140px"
                  placeholder="报名名额"
                />
              </template>
              <template v-else-if="column.key === 'action'">
                <a-button type="link" size="small" danger @click="removeGroupRow(index)">删除</a-button>
              </template>
            </template>
            <a-table-column title="级别" key="level" data-index="level" width="100" />
            <a-table-column title="舞种" key="danceType" data-index="danceType" width="140" />
            <a-table-column title="出生年份" key="birth" width="140" />
            <a-table-column title="报名名额" key="quota" width="180" />
            <a-table-column title="操作" key="action" width="100" />
          </a-table>
          <a-space v-if="addableGroupOptions.length" style="margin-bottom: 16px">
            <a-select
              v-model:value="addGroupKey"
              placeholder="添加已删除的组别组合"
              style="width: 220px"
              :options="addableGroupOptions"
            />
            <a-button @click="addGroupRow(addGroupKey)">添加组别</a-button>
          </a-space>
        </template>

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
        </a-row>

        <a-collapse ghost>
          <a-collapse-panel key="rules" header="高级：积分规则 JSON（选填）">
            <a-form-item label="积分规则 scoreRules">
              <a-textarea v-model:value="form.scoreRules" :rows="3" class="mono" />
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
