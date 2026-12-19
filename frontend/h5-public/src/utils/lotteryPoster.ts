export interface LotteryPosterData {
  eventName: string
  name: string
  genreLabel: string
  ageGroup: string
  slot: string
  drawnAt: string
  autoDrawn: boolean
}

function roundRect(ctx: CanvasRenderingContext2D, x: number, y: number, w: number, h: number, r: number) {
  ctx.beginPath()
  ctx.moveTo(x + r, y)
  ctx.arcTo(x + w, y, x + w, y + h, r)
  ctx.arcTo(x + w, y + h, x, y + h, r)
  ctx.arcTo(x, y + h, x, y, r)
  ctx.arcTo(x, y, x + w, y, r)
  ctx.closePath()
}

function drawStamp(ctx: CanvasRenderingContext2D, cx: number, cy: number) {
  ctx.save()
  ctx.translate(cx, cy)
  ctx.rotate(-0.28)
  ctx.strokeStyle = 'rgba(196, 62, 62, 0.85)'
  ctx.lineWidth = 6
  ctx.beginPath()
  ctx.arc(0, 0, 92, 0, Math.PI * 2)
  ctx.stroke()
  ctx.lineWidth = 2
  ctx.beginPath()
  ctx.arc(0, 0, 78, 0, Math.PI * 2)
  ctx.stroke()
  ctx.fillStyle = 'rgba(196, 62, 62, 0.88)'
  ctx.font = 'bold 44px "PingFang SC", "Microsoft YaHei", sans-serif'
  ctx.textAlign = 'center'
  ctx.textBaseline = 'middle'
  ctx.fillText('已抽签', 0, 2)
  ctx.restore()
}

/** 在本地 Canvas 生成抽签结果图片（不上传服务端），返回 PNG dataURL。 */
export async function generateLotteryPoster(data: LotteryPosterData): Promise<string> {
  const W = 750
  const H = 1000
  const canvas = document.createElement('canvas')
  const scale = Math.min(window.devicePixelRatio || 1, 2)
  canvas.width = W * scale
  canvas.height = H * scale
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('当前浏览器不支持 Canvas')
  ctx.scale(scale, scale)

  // 背景
  const bg = ctx.createLinearGradient(0, 0, W, H)
  bg.addColorStop(0, '#17243d')
  bg.addColorStop(0.55, '#243a63')
  bg.addColorStop(1, '#ad8a51')
  ctx.fillStyle = bg
  ctx.fillRect(0, 0, W, H)

  // 光晕装饰
  ctx.fillStyle = 'rgba(255, 255, 255, 0.06)'
  ctx.beginPath()
  ctx.arc(660, 130, 180, 0, Math.PI * 2)
  ctx.fill()
  ctx.beginPath()
  ctx.arc(90, 870, 220, 0, Math.PI * 2)
  ctx.fill()

  // 主卡片
  ctx.save()
  ctx.shadowColor = 'rgba(0, 0, 0, 0.25)'
  ctx.shadowBlur = 30
  ctx.shadowOffsetY = 12
  ctx.fillStyle = '#ffffff'
  roundRect(ctx, 56, 120, 638, 770, 36)
  ctx.fill()
  ctx.restore()

  // 顶部标题
  ctx.fillStyle = 'rgba(255, 255, 255, 0.85)'
  ctx.font = '24px "PingFang SC", "Microsoft YaHei", sans-serif'
  ctx.textAlign = 'center'
  ctx.fillText('优舞盟 · 抽签结果', W / 2, 82)

  // 赛事名
  ctx.fillStyle = '#1d2b45'
  ctx.font = 'bold 36px "PingFang SC", "Microsoft YaHei", sans-serif'
  ctx.textAlign = 'center'
  ctx.fillText(data.eventName || '赛事抽签', W / 2, 215, 560)

  // 分隔线
  ctx.strokeStyle = '#e6e8ef'
  ctx.lineWidth = 2
  ctx.beginPath()
  ctx.moveTo(120, 255)
  ctx.lineTo(630, 255)
  ctx.stroke()

  // 选手姓名
  ctx.fillStyle = '#8a93a6'
  ctx.font = '24px "PingFang SC", "Microsoft YaHei", sans-serif'
  ctx.fillText('参 赛 选 手', W / 2, 315)
  ctx.fillStyle = '#1d2b45'
  ctx.font = 'bold 52px "PingFang SC", "Microsoft YaHei", sans-serif'
  ctx.fillText(data.name, W / 2, 380, 520)

  // 舞种 / 年龄组
  ctx.fillStyle = '#5d6780'
  ctx.font = '28px "PingFang SC", "Microsoft YaHei", sans-serif'
  ctx.fillText(`${data.genreLabel} · ${data.ageGroup}`, W / 2, 435)

  // 槽位主视觉
  const slotBg = ctx.createLinearGradient(200, 500, 550, 680)
  slotBg.addColorStop(0, '#22375d')
  slotBg.addColorStop(1, '#315084')
  ctx.fillStyle = slotBg
  roundRect(ctx, 190, 490, 370, 175, 28)
  ctx.fill()
  ctx.fillStyle = 'rgba(255, 255, 255, 0.65)'
  ctx.font = '22px "PingFang SC", "Microsoft YaHei", sans-serif'
  ctx.fillText('出 场 顺 序', W / 2, 532)
  ctx.fillStyle = '#ffe6ad'
  ctx.font = 'bold 88px "PingFang SC", "Microsoft YaHei", sans-serif'
  ctx.textBaseline = 'middle'
  ctx.fillText(data.slot, W / 2, 608)
  ctx.textBaseline = 'alphabetic'

  // 备注
  ctx.fillStyle = '#8a93a6'
  ctx.font = '24px "PingFang SC", "Microsoft YaHei", sans-serif'
  ctx.fillText(data.autoDrawn ? '系统自动分配' : '本人抽取', W / 2, 725)
  ctx.fillText(`抽签时间：${data.drawnAt}`, W / 2, 770, 560)

  // 印章
  if (data.autoDrawn) {
    ctx.fillStyle = 'rgba(29, 43, 69, 0.35)'
  }
  drawStamp(ctx, 570, 790)

  // 底部提示
  ctx.fillStyle = 'rgba(255, 255, 255, 0.75)'
  ctx.font = '22px "PingFang SC", "Microsoft YaHei", sans-serif'
  ctx.textAlign = 'center'
  ctx.fillText('请截图或长按图片保存，比赛当天请准时到场', W / 2, 950, 620)

  return canvas.toDataURL('image/png')
}
