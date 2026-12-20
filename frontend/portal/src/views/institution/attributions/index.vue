<script setup lang="ts">
import { onMounted, ref } from "vue";
import {
  services,
  type institutionv1_EventStudentInstitution
} from "@/services";
import { usePagedList } from "@/composables/usePagedList";
import PageHeader from "@/views/institution/components/PageHeader.vue";
import { formatTime } from "@/utils/format";
import {
  ATTRIBUTION_SOURCE_LABELS,
  ATTRIBUTION_STATUS_LABELS,
  labelOf,
  statusTagClass,
  toOptions
} from "@/utils/institutionLabels";

const status = ref("");
const source = ref("");
const eventId = ref("");

const { rows, loading, loadingMore, error, nextToken, reload, loadMore } =
  usePagedList<institutionv1_EventStudentInstitution>(async pageToken => {
    const clauses: string[] = [];
    if (status.value) clauses.push(`status="${status.value}"`);
    if (source.value) clauses.push(`source="${source.value}"`);
    const ev = eventId.value.trim();
    if (ev) {
      clauses.push(`event_id="${ev.replace(/\\/g, "\\\\").replace(/"/g, '\\"')}"`);
    }
    const res =
      await services.institutionAttribution.ListMyInstitutionAttributions({
        pageSize: 20,
        pageToken,
        filter: clauses.length ? clauses.join(" AND ") : undefined,
        orderBy: "created_at desc"
      });
    return { items: res.attributions ?? [], nextToken: res.nextPageToken };
  });

function resetFilters() {
  status.value = "";
  source.value = "";
  eventId.value = "";
  reload();
}

onMounted(reload);
</script>

<template>
  <div class="uw-stack">
    <PageHeader
      title="学员归属"
      subtitle="查看本机构在各赛事中的学员归属记录。"
    />

    <section class="uw-card">
      <div class="uw-toolbar">
        <div class="uw-field">
          <label class="uw-label" for="attr-status">归属状态</label>
          <select id="attr-status" v-model="status" class="uw-select">
            <option value="">全部状态</option>
            <option
              v-for="item in toOptions(ATTRIBUTION_STATUS_LABELS)"
              :key="item.value"
              :value="item.value"
            >
              {{ item.label }}
            </option>
          </select>
        </div>
        <div class="uw-field">
          <label class="uw-label" for="attr-source">归属来源</label>
          <select id="attr-source" v-model="source" class="uw-select">
            <option value="">全部来源</option>
            <option
              v-for="item in toOptions(ATTRIBUTION_SOURCE_LABELS)"
              :key="item.value"
              :value="item.value"
            >
              {{ item.label }}
            </option>
          </select>
        </div>
        <div class="uw-field">
          <label class="uw-label" for="attr-event">赛事 ID</label>
          <input
            id="attr-event"
            v-model="eventId"
            class="uw-input"
            type="text"
            placeholder="可选，输入赛事 UUID"
            autocomplete="off"
            @keyup.enter="reload"
          />
        </div>
        <button
          type="button"
          class="uw-btn uw-btn--primary"
          :disabled="loading"
          @click="reload"
        >
          {{ loading ? "查询中…" : "查询" }}
        </button>
        <button
          type="button"
          class="uw-btn uw-btn--secondary"
          :disabled="loading"
          @click="resetFilters"
        >
          重置
        </button>
      </div>
    </section>

    <div v-if="error" class="uw-error">{{ error }}</div>

    <div v-if="loading" class="uw-state uw-error-state">
      <div class="uw-spinner" />
      <p>正在加载归属记录…</p>
    </div>

    <div v-else-if="!rows.length && !error" class="uw-state uw-error-state">
      <div class="uw-state-icon">归</div>
      <h1>暂无归属记录</h1>
      <p>家长报名时选择本机构、认领申请通过或后台指定后，归属记录会显示在这里。</p>
    </div>

    <template v-else-if="rows.length">
      <section class="uw-list">
        <article v-for="item in rows" :key="item.id" class="uw-item">
          <div class="uw-item-head">
            <div class="uw-item-title">学员归属</div>
            <div class="uw-item-tags">
              <span
                class="uw-tag"
                :class="statusTagClass(item.status)"
              >
                {{ labelOf(ATTRIBUTION_STATUS_LABELS, item.status) }}
              </span>
              <span class="uw-tag uw-tag--soft">
                {{ labelOf(ATTRIBUTION_SOURCE_LABELS, item.source) }}
              </span>
            </div>
          </div>
          <div class="uw-item-grid">
            <div class="uw-kv">
              <span class="uw-kv-label">赛事 ID</span>
              <span class="uw-kv-value uw-break">{{ item.eventId || "-" }}</span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">选手 ID</span>
              <span class="uw-kv-value uw-break">{{ item.playerId || "-" }}</span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">创建时间</span>
              <span class="uw-kv-value uw-mono">
                {{ formatTime(item.createdAt) }}
              </span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">更新时间</span>
              <span class="uw-kv-value uw-mono">
                {{ formatTime(item.updatedAt) }}
              </span>
            </div>
            <div v-if="item.revokedAt" class="uw-kv">
              <span class="uw-kv-label">撤销时间</span>
              <span class="uw-kv-value uw-mono">
                {{ formatTime(item.revokedAt) }}
              </span>
            </div>
            <div v-if="item.revokeReason" class="uw-kv">
              <span class="uw-kv-label">撤销原因</span>
              <span class="uw-kv-value">{{ item.revokeReason }}</span>
            </div>
            <div class="uw-kv">
              <span class="uw-kv-label">归属 ID</span>
              <span class="uw-kv-value uw-break">{{ item.id || "-" }}</span>
            </div>
          </div>
        </article>
      </section>

      <div v-if="nextToken" class="uw-list-foot">
        <button
          type="button"
          class="uw-btn uw-btn--secondary"
          :disabled="loadingMore"
          @click="loadMore"
        >
          {{ loadingMore ? "加载中…" : "加载更多" }}
        </button>
      </div>
    </template>
  </div>
</template>
