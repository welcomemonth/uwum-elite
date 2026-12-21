import { services } from "../services/index";
import type { ContentEntry, ContentKey, ContentValue } from "../types/models";

function parseContentValue(raw: string | undefined): ContentValue {
  const empty: ContentValue = { text: "" };
  if (!raw) {
    return empty;
  }
  try {
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
      return empty;
    }
    const text =
      typeof parsed.text === "string"
        ? parsed.text
        : typeof parsed.title === "string"
          ? parsed.title
          : "";
    return {
      text,
      image_url: typeof parsed.image_url === "string" ? parsed.image_url : undefined,
      online_at: typeof parsed.online_at === "string" ? parsed.online_at : undefined,
      offline_at: typeof parsed.offline_at === "string" ? parsed.offline_at : undefined,
    };
  } catch {
    return empty;
  }
}

/** 公开内容读取（GET /v1/contents/{key}，免登录）。 */
export async function getContent(key: ContentKey): Promise<ContentEntry> {
  const entry = await services.system.GetContent({ key });
  return {
    key,
    value: parseContentValue(entry.value),
    updated_at: entry.updatedAt ?? "",
  };
}
