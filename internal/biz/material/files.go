package material

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"path/filepath"
	"strings"
	"time"
)

// 上传限制常量（与系统 API 文档一致）。
const (
	maxPhotoSize      = 10 * 1024 * 1024
	maxAudioSize      = 100 * 1024 * 1024
	maxPhotoPixels    = 40_000_000
	avatarMaxEdge     = 512
	avatarJPEGQuality = 85
	maxAudioDuration  = 4 * time.Minute
)

// MPEG Layer III 码率表（kbps），下标为帧头 bitrate_index。
var (
	mpeg1Layer3Bitrates = [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
	mpeg2Layer3Bitrates = [16]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
)

// validatePhoto 校验证件照文件，并生成最长边 512px 的 JPEG 头像副本。
// 返回落盘扩展名（jpg / png）、MIME 类型与头像 JPEG 字节。
func validatePhoto(originalName string, data []byte) (ext, mimeType string, avatar []byte, err error) {
	if len(data) == 0 || len(data) > maxPhotoSize {
		return "", "", nil, invalidMaterialFile("证件照大小必须在 1 字节到 10MB 之间")
	}
	switch strings.ToLower(filepath.Ext(originalName)) {
	case ".jpg", ".jpeg":
		ext = "jpg"
		mimeType = "image/jpeg"
		cfg, cfgErr := jpeg.DecodeConfig(bytes.NewReader(data))
		if cfgErr != nil {
			return "", "", nil, invalidMaterialFile("文件内容不是合法 JPEG 图片")
		}
		if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxPhotoPixels {
			return "", "", nil, invalidMaterialFile("图片像素尺寸异常")
		}
		img, decErr := jpeg.Decode(bytes.NewReader(data))
		if decErr != nil {
			return "", "", nil, invalidMaterialFile("无法解析 JPEG 图片")
		}
		avatar, err = encodeAvatar(img)
		if err != nil {
			return "", "", nil, invalidMaterialFile("生成头像副本失败")
		}
	case ".png":
		ext = "png"
		mimeType = "image/png"
		cfg, cfgErr := png.DecodeConfig(bytes.NewReader(data))
		if cfgErr != nil {
			return "", "", nil, invalidMaterialFile("文件内容不是合法 PNG 图片")
		}
		if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxPhotoPixels {
			return "", "", nil, invalidMaterialFile("图片像素尺寸异常")
		}
		img, decErr := png.Decode(bytes.NewReader(data))
		if decErr != nil {
			return "", "", nil, invalidMaterialFile("无法解析 PNG 图片")
		}
		avatar, err = encodeAvatar(img)
		if err != nil {
			return "", "", nil, invalidMaterialFile("生成头像副本失败")
		}
	default:
		return "", "", nil, invalidMaterialFile("证件照仅支持 png / jpg")
	}
	return ext, mimeType, avatar, nil
}

// encodeAvatar 生成最长边不超过 512px 的 JPEG 头像副本。
func encodeAvatar(src image.Image) ([]byte, error) {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return nil, errors.New("empty image")
	}
	dw, dh := fitAvatarDimensions(sw, sh, avatarMaxEdge)
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	// 先填充白色背景，透明 PNG 转 JPEG 时不会变黑
	for y := 0; y < dh; y++ {
		for x := 0; x < dw; x++ {
			dst.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	// 最近邻缩放，满足头像副本尺寸要求即可
	for y := 0; y < dh; y++ {
		sy := b.Min.Y + y*sh/dh
		for x := 0; x < dw; x++ {
			sx := b.Min.X + x*sw/dw
			r, g, bl, a := src.At(sx, sy).RGBA()
			// 将源像素按 alpha 叠加到白色背景上（RGBA 返回预乘 alpha 的 16 位值）
			const maxChannel = 0xffff
			r = r + (maxChannel - a)
			g = g + (maxChannel - a)
			bl = bl + (maxChannel - a)
			dst.SetRGBA(x, y, color.RGBA{
				R: uint8(r >> 8),
				G: uint8(g >> 8),
				B: uint8(bl >> 8),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: avatarJPEGQuality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// fitAvatarDimensions 按最长边等比缩放计算目标尺寸。
func fitAvatarDimensions(w, h, maxEdge int) (int, int) {
	if w <= maxEdge && h <= maxEdge {
		return w, h
	}
	if w >= h {
		return maxEdge, max(1, h*maxEdge/w)
	}
	return max(1, w*maxEdge/h), maxEdge
}

// ValidateAudioFile 校验舞蹈音频文件（仅 mp3、≤100MB、可解析且时长 ≤4 分钟）。
// 供报名资料与音频核对等模块复用同一套校验口径。
func ValidateAudioFile(originalName string, data []byte) error {
	_, _, err := validateAudio(originalName, data)
	return err
}

// validateAudio 校验舞蹈音频：仅 mp3、≤100MB、可解析帧头、时长 ≤4 分钟。
func validateAudio(originalName string, data []byte) (ext, mimeType string, err error) {
	if strings.ToLower(filepath.Ext(originalName)) != ".mp3" {
		return "", "", invalidMaterialFile("舞蹈音频仅支持 mp3")
	}
	if len(data) == 0 || len(data) > maxAudioSize {
		return "", "", invalidMaterialFile("音频大小必须在 1 字节到 100MB 之间")
	}
	duration, frames, parseErr := parseMP3Duration(data)
	if parseErr != nil || frames == 0 {
		return "", "", invalidMaterialFile("无法解析音频，请重新导出为有效 mp3")
	}
	if duration > maxAudioDuration {
		return "", "", invalidMaterialFile("音频时长不能超过 4 分钟")
	}
	return "mp3", "audio/mpeg", nil
}

// parseMP3Duration 解析 MPEG Layer III 帧头并累计时长，返回总时长与帧数。
// 不支持完整解码，仅做上传校验所需的帧结构与时长估算。
func parseMP3Duration(data []byte) (time.Duration, int, error) {
	pos := 0
	// 跳过 ID3v2 标签
	if len(data) >= 10 && string(data[:3]) == "ID3" {
		size := int(data[6])<<21 | int(data[7])<<14 | int(data[8])<<7 | int(data[9])
		pos = 10 + size
		if data[5]&0x10 != 0 {
			pos += 10 // footer
		}
	}
	if pos < 0 || pos >= len(data) {
		return 0, 0, errors.New("mp3 has no frame data")
	}

	var totalSamples int64
	var sampleRate int
	frames := 0
	for pos+4 <= len(data) {
		// ID3v1 尾部标签
		if pos+3 <= len(data) && string(data[pos:pos+3]) == "TAG" {
			break
		}
		b0, b1, b2 := data[pos], data[pos+1], data[pos+2]
		// 帧同步：11 位全 1
		if b0 != 0xFF || b1&0xE0 != 0xE0 {
			break
		}
		versionBits := (b1 >> 3) & 0x03
		layerBits := (b1 >> 1) & 0x03
		// 仅支持 Layer III（bits=01）；versionBits=01 为保留值
		if versionBits == 1 || layerBits != 1 {
			return 0, 0, fmt.Errorf("unsupported mp3 header")
		}
		bitrateIdx := (b2 >> 4) & 0x0F
		sampleIdx := (b2 >> 2) & 0x03
		padding := int((b2 >> 1) & 0x01)
		if bitrateIdx == 0 || bitrateIdx == 15 || sampleIdx == 3 {
			return 0, 0, fmt.Errorf("invalid mp3 frame header")
		}

		var bitrate, sr, samplesPerFrame, frameLen int
		switch versionBits {
		case 3: // MPEG1
			bitrate = mpeg1Layer3Bitrates[bitrateIdx]
			sr = [3]int{44100, 48000, 32000}[sampleIdx]
			samplesPerFrame = 1152
			frameLen = 144*bitrate*1000/sr + padding
		case 2: // MPEG2
			bitrate = mpeg2Layer3Bitrates[bitrateIdx]
			sr = [3]int{22050, 24000, 16000}[sampleIdx]
			samplesPerFrame = 576
			frameLen = 72*bitrate*1000/sr + padding
		default: // MPEG2.5
			bitrate = mpeg2Layer3Bitrates[bitrateIdx]
			sr = [3]int{11025, 12000, 8000}[sampleIdx]
			samplesPerFrame = 576
			frameLen = 72*bitrate*1000/sr + padding
		}
		if bitrate <= 0 || sr <= 0 || frameLen < 4 {
			return 0, 0, fmt.Errorf("invalid mp3 frame length")
		}
		if pos+frameLen > len(data) {
			if frames == 0 {
				return 0, 0, fmt.Errorf("truncated mp3 frame")
			}
			break
		}
		if sampleRate == 0 {
			sampleRate = sr
		}
		totalSamples += int64(samplesPerFrame)
		frames++
		pos += frameLen
	}
	if frames == 0 || sampleRate == 0 {
		return 0, 0, fmt.Errorf("no valid mp3 frame found")
	}
	duration := time.Duration(float64(totalSamples) / float64(sampleRate) * float64(time.Second))
	return duration, frames, nil
}
