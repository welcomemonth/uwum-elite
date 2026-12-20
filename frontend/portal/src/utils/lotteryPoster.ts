export interface LotteryPosterData {
  eventName: string;
  name: string;
  genreLabel: string;
  ageGroup: string;
  slot: string;
  drawnAt: string;
  autoDrawn: boolean;
}

/** 设计语言色板（与 src/style/public.css 保持一致）。 */
const COLORS = {
  yellow: "#ffc233",
  yellowSoft: "#fff4d6",
  purple: "#5423e7",
  bg: "#f4f1e8",
  card: "#fffdf8",
  ink: "#121217",
  muted: "#6c6c89",
  white: "#ffffff"
};

const FONT_FAMILY = '"PingFang SC", "Microsoft YaHei", sans-serif';

/** 按最大宽度换行绘制居中文本，最多两行，超出以省略号截断。 */
function drawCenteredText(
  ctx: CanvasRenderingContext2D,
  text: string,
  cx: number,
  y: number,
  maxWidth: number,
  lineHeight: number,
  maxLines = 2
) {
  const chars = Array.from(text || "");
  const lines: string[] = [];
  let current = "";
  for (const ch of chars) {
    if (ctx.measureText(current + ch).width > maxWidth && current) {
      lines.push(current);
      current = ch;
      if (lines.length === maxLines) break;
    } else {
      current += ch;
    }
  }
  if (lines.length < maxLines && current) {
    lines.push(current);
  }
  if (lines.length === maxLines && chars.join("") !== lines.join("")) {
    const last = lines[maxLines - 1];
    let trimmed = last;
    while (trimmed && ctx.measureText(`${trimmed}…`).width > maxWidth) {
      trimmed = trimmed.slice(0, -1);
    }
    lines[maxLines - 1] = `${trimmed}…`;
  }
  lines.forEach((line, index) => {
    ctx.fillText(line, cx, y + index * lineHeight);
  });
}

function drawStamp(ctx: CanvasRenderingContext2D, cx: number, cy: number) {
  ctx.save();
  ctx.translate(cx, cy);
  ctx.rotate(-0.22);
  ctx.strokeStyle = COLORS.purple;
  ctx.lineWidth = 6;
  ctx.strokeRect(-88, -48, 176, 96);
  ctx.lineWidth = 2;
  ctx.strokeRect(-78, -38, 156, 76);
  ctx.fillStyle = COLORS.purple;
  ctx.font = `bold 40px ${FONT_FAMILY}`;
  ctx.textAlign = "center";
  ctx.textBaseline = "middle";
  ctx.fillText("已抽签", 0, 2);
  ctx.restore();
}

/** 在本地 Canvas 生成抽签结果图片（不上传服务端），返回 PNG dataURL。 */
export async function generateLotteryPoster(
  data: LotteryPosterData
): Promise<string> {
  const W = 750;
  const H = 1000;
  const canvas = document.createElement("canvas");
  const scale = Math.min(window.devicePixelRatio || 1, 2);
  canvas.width = W * scale;
  canvas.height = H * scale;
  const ctx = canvas.getContext("2d");
  if (!ctx) throw new Error("当前浏览器不支持 Canvas");
  ctx.scale(scale, scale);

  // 页面底色
  ctx.fillStyle = COLORS.bg;
  ctx.fillRect(0, 0, W, H);

  // 顶部黑色品牌条
  ctx.fillStyle = COLORS.ink;
  ctx.fillRect(0, 0, W, 104);
  ctx.fillStyle = COLORS.yellow;
  ctx.fillRect(48, 32, 40, 40);
  ctx.fillStyle = COLORS.yellow;
  ctx.font = `bold 28px ${FONT_FAMILY}`;
  ctx.textAlign = "center";
  ctx.textBaseline = "middle";
  ctx.fillText("优", 68, 53);
  ctx.fillStyle = COLORS.white;
  ctx.font = `bold 22px ${FONT_FAMILY}`;
  ctx.textAlign = "left";
  ctx.fillText("优舞盟 · 抽签结果", 108, 53);

  // 主卡片（直角黑描边，无阴影）
  ctx.fillStyle = COLORS.card;
  ctx.fillRect(48, 132, 654, 760);
  ctx.strokeStyle = COLORS.ink;
  ctx.lineWidth = 4;
  ctx.strokeRect(48, 132, 654, 760);

  // 顶部黄色色块装饰
  ctx.fillStyle = COLORS.yellow;
  ctx.fillRect(48, 132, 654, 14);

  ctx.textAlign = "center";
  ctx.textBaseline = "alphabetic";

  // 赛事名
  ctx.fillStyle = COLORS.ink;
  ctx.font = `bold 36px ${FONT_FAMILY}`;
  drawCenteredText(
    ctx,
    data.eventName || "赛事抽签",
    W / 2,
    228,
    560,
    46,
    2
  );

  // 分隔线
  ctx.fillStyle = COLORS.ink;
  ctx.fillRect(96, 296, W - 192, 2);

  // 选手姓名
  ctx.fillStyle = COLORS.muted;
  ctx.font = `bold 20px ${FONT_FAMILY}`;
  ctx.fillText("参 赛 选 手", W / 2, 348);
  ctx.fillStyle = COLORS.ink;
  ctx.font = `bold 56px ${FONT_FAMILY}`;
  drawCenteredText(ctx, data.name, W / 2, 420, 540, 0, 1);

  // 舞种 / 年龄组
  ctx.fillStyle = COLORS.muted;
  ctx.font = `24px ${FONT_FAMILY}`;
  ctx.fillText(
    [data.genreLabel, data.ageGroup].filter(Boolean).join(" · "),
    W / 2,
    474,
    540
  );

  // 出场顺序主视觉：黄底黑框
  ctx.fillStyle = COLORS.yellow;
  ctx.fillRect(174, 528, 402, 188);
  ctx.strokeStyle = COLORS.ink;
  ctx.lineWidth = 4;
  ctx.strokeRect(174, 528, 402, 188);
  ctx.fillStyle = COLORS.ink;
  ctx.font = `bold 22px ${FONT_FAMILY}`;
  ctx.fillText("出 场 顺 序", W / 2, 572);
  ctx.font = `bold 92px ${FONT_FAMILY}`;
  ctx.textBaseline = "middle";
  ctx.fillText(data.slot, W / 2, 650);
  ctx.textBaseline = "alphabetic";

  // 备注
  if (data.autoDrawn) {
    ctx.fillStyle = COLORS.purple;
    ctx.font = `bold 24px ${FONT_FAMILY}`;
    ctx.fillText("系统自动分配", W / 2, 768);
  } else {
    ctx.fillStyle = COLORS.ink;
    ctx.font = `bold 24px ${FONT_FAMILY}`;
    ctx.fillText("本人抽取", W / 2, 768);
  }
  ctx.fillStyle = COLORS.muted;
  ctx.font = `22px ${FONT_FAMILY}`;
  ctx.fillText(`抽签时间：${data.drawnAt}`, W / 2, 812, 540);

  // 印章
  drawStamp(ctx, 568, 802);

  // 底部提示
  ctx.fillStyle = COLORS.muted;
  ctx.font = `20px ${FONT_FAMILY}`;
  ctx.fillText("请截图或长按图片保存，比赛当天请准时到场", W / 2, 946, 620);

  return canvas.toDataURL("image/png");
}
