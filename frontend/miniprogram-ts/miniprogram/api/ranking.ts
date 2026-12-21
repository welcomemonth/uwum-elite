import { services } from "../services/index";
import type {
  DancerDetail,
  DancerEventItem,
  InstitutionRanking,
  RankingBoard,
  RankingConfig,
  RankingDirectEntry,
  RankingEntry,
} from "../types/models";
import { nullableString } from "../utils/format";
import { absoluteUrl } from "../utils/url";

const ZERO_UUID = "00000000-0000-0000-0000-000000000000";

function pickPointId(pointId?: string, playerId?: string): string {
  if (pointId && pointId !== ZERO_UUID) {
    return pointId;
  }
  return playerId ?? "";
}

/** 榜单首页配置（GET /v1/config，免鉴权）。 */
export async function getRankingConfig(): Promise<RankingConfig> {
  const res = await services.miniapp.GetConfig({});
  return {
    season: res.season ?? "",
    title: res.title ?? "",
    subtitle: res.subtitle ?? "",
    levels: (res.levels ?? []).map((item) => ({
      value: item.value ?? "",
      label: item.label ?? "",
    })),
    dance_styles: (res.danceStyles ?? []).map((item) => ({
      value: item.value ?? "",
      label: item.label ?? "",
    })),
    advance_quota: res.advanceQuota ?? 20,
    updated_at: nullableString(res.updatedAt),
  };
}

/** 指定榜单的直通榜与积分榜（GET /v1/ranking，免鉴权）。 */
export async function getRanking(level: string, danceType: string): Promise<RankingBoard> {
  const res = await services.ranking.PublicRanking({
    level,
    danceType,
    seasonId: "",
  });
  const direct: RankingDirectEntry[] = (res.direct ?? []).map((item) => ({
    id: pickPointId(item.pointId, item.playerId),
    name: item.name ?? "",
    avatar_url: item.avatarUrl ? absoluteUrl(item.avatarUrl) : "",
    total_points: item.totalPoints ?? 0,
  }));
  const ranking: RankingEntry[] = (res.ranking ?? []).map((item) => ({
    id: pickPointId(item.pointId, item.playerId),
    rank: item.rank ?? 0,
    name: item.name ?? "",
    avatar_url: item.avatarUrl ? absoluteUrl(item.avatarUrl) : "",
    total_points: item.totalPoints ?? 0,
    is_direct: !!item.isDirect,
  }));
  return {
    board_id: res.boardId ?? "",
    updated_at: nullableString(res.updatedAt),
    direct,
    ranking,
  };
}

/** 机构年度榜（GET /v1/institution/ranking，免鉴权）。 */
export async function getInstitutionRanking(): Promise<InstitutionRanking> {
  const res = await services.ranking.PublicInstitutionRanking({ seasonId: "" });
  return {
    updated_at: nullableString(res.updatedAt),
    institutions: (res.institutions ?? []).map((item) => ({
      rank: item.rank ?? 0,
      name: item.name ?? "",
      total_points: item.totalPoints ?? 0,
      player_count: item.playerCount ?? 0,
      honor: nullableString(item.honor),
    })),
  };
}

/** 选手积分详情（GET /v1/dancers/{entry_id}，免鉴权）。 */
export async function getDancerDetail(entryId: string): Promise<DancerDetail> {
  const res = await services.ranking.PublicDancer({ entryId });
  const toEvents = (
    list: Array<{
      eventName?: string;
      eventDate?: string;
      level?: string;
      award?: string;
      points?: number;
    }> | undefined,
  ): DancerEventItem[] =>
    (list ?? []).map((item) => ({
      event_name: item.eventName ?? "",
      event_date: nullableString(item.eventDate),
      level: item.level ?? "",
      award: item.award ?? "",
      points: item.points ?? 0,
    }));
  return {
    id: res.id ?? "",
    name: res.name ?? "",
    avatar_url: res.avatarUrl ? absoluteUrl(res.avatarUrl) : "",
    board: {
      level: res.board?.level ?? "",
      dance_type: res.board?.danceType ?? "",
    },
    rank: res.rank ?? 0,
    total_points: res.totalPoints ?? 0,
    counted_events: toEvents(res.countedEvents),
    history: toEvents(res.history),
    honors: res.honors ?? [],
    qualification: res.qualification
      ? {
          type: res.qualification.type ?? "",
          source: res.qualification.source ?? "",
        }
      : null,
  };
}
