// Package excel 封装后台导入导出的 xlsx 写入能力。
// 统一处理表头样式、列宽、时间格式、金额（分→元）与临时资源清理，
// 供名单导出、成绩模板/奖金表、抽签名单等场景复用。
package excel

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/xuri/excelize/v2"
)

// 导出格式常量。
const (
	// TimeLayout 是导出时间的统一展示格式（按 DefaultLocation 时区）。
	TimeLayout = "2006-01-02 15:04:05"
	// MoneyNumFmt 是金额单元格的 Excel 数字格式（元，保留两位小数）。
	MoneyNumFmt = "0.00"
	// moneyPrecision 是金额写入时的小数位数。
	moneyPrecision = 2
)

// DefaultLocation 是导出时间默认使用的时区（北京时间）。
// 数据库时间统一按 UTC 存储，导出面向后台用户时转换为东八区展示。
var DefaultLocation = time.FixedZone("CST", 8*60*60)

// ErrNoSheets 表示未提供任何工作表。
var ErrNoSheets = errors.New("excel: at least one sheet is required")

// Money 是以「分」为单位的金额类型。
// 写入单元格时自动换算为「元」并按两位小数写入数值单元格。
type Money int64

// FormatTime 将时间格式化为统一展示格式；零值返回空串。
func FormatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(DefaultLocation).Format(TimeLayout)
}

// Column 描述工作表的一列。
type Column struct {
	// Header 是表头文字。
	Header string
	// Width 是固定列宽；<= 0 时按表头与单元格内容自动估算。
	Width float64
	// Text 为 true 时整列按文本格式（@）写入，避免长数字被 Excel 转为科学计数法。
	Text bool
}

// Sheet 描述一个待写入的工作表。
type Sheet struct {
	// Name 是工作表名；为空时使用 Sheet1、Sheet2 等默认名。
	Name string
	// Columns 定义列顺序与表头。
	Columns []Column
	// Rows 是数据行，单元格值支持：
	//   string / *string / nil / 整数与浮点 / bool /
	//   time.Time / *time.Time（按 TimeLayout 展示）/
	//   Money / *Money（元，两位小数）。
	// 缺失的尾部单元格按空串补齐；行列数超出 Columns 时返回错误。
	Rows [][]any
}

// WriteWorkbook 将工作表写入内存并返回 xlsx 字节，便于 HTTP 响应或继续处理。
func WriteWorkbook(sheets ...Sheet) ([]byte, error) {
	var buf bytes.Buffer
	if err := WriteTo(&buf, sheets...); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// WriteTo 将工作表流式写入 w。内部 excelize 文件会在返回前 Close 清理临时资源。
func WriteTo(w io.Writer, sheets ...Sheet) error {
	if w == nil {
		return errors.New("excel: writer is nil")
	}
	f, err := build(sheets...)
	if err != nil {
		return err
	}
	// Close 负责释放 excelize 内部临时文件与缓存。
	defer f.Close()
	_, err = f.WriteTo(w)
	return err
}

// WriteTempFile 将工作表写入 dir 下的临时 xlsx 文件，返回文件路径与清理函数。
// 调用方使用完文件后必须调用 cleanup 删除临时文件。
func WriteTempFile(dir string, sheets ...Sheet) (path string, cleanup func(), err error) {
	f, err := build(sheets...)
	if err != nil {
		return "", nil, err
	}
	defer f.Close()

	tmp, err := os.CreateTemp(dir, "uwum-export-*.xlsx")
	if err != nil {
		return "", nil, err
	}
	tmpPath := tmp.Name()
	cleanup = func() { _ = os.Remove(tmpPath) }

	if _, err := f.WriteTo(tmp); err != nil {
		_ = tmp.Close()
		cleanup()
		return "", nil, err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return "", nil, err
	}
	return tmpPath, cleanup, nil
}

// build 构造 excelize 工作簿并按 Sheet 定义写入内容与样式。
func build(sheets ...Sheet) (*excelize.File, error) {
	if len(sheets) == 0 {
		return nil, ErrNoSheets
	}
	f := excelize.NewFile()
	success := false
	defer func() {
		if !success {
			_ = f.Close()
		}
	}()

	headerStyle, err := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true},
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"#E7E6E6"}},
		Alignment: &excelize.Alignment{
			Horizontal: "center",
			Vertical:   "center",
			WrapText:   true,
		},
	})
	if err != nil {
		return nil, err
	}
	moneyFmt := MoneyNumFmt
	moneyStyle, err := f.NewStyle(&excelize.Style{
		CustomNumFmt: &moneyFmt,
		Alignment:    &excelize.Alignment{Horizontal: "right"},
	})
	if err != nil {
		return nil, err
	}
	textFmt := "@"
	textStyle, err := f.NewStyle(&excelize.Style{
		CustomNumFmt: &textFmt,
	})
	if err != nil {
		return nil, err
	}

	usedNames := make(map[string]struct{}, len(sheets))
	for i, sheet := range sheets {
		name := strings.TrimSpace(sheet.Name)
		if name == "" {
			name = fmt.Sprintf("Sheet%d", i+1)
		}
		if err := validateSheetName(name); err != nil {
			return nil, err
		}
		if _, dup := usedNames[name]; dup {
			return nil, fmt.Errorf("excel: duplicate sheet name %q", name)
		}
		usedNames[name] = struct{}{}

		if i == 0 {
			if name != "Sheet1" {
				if err := f.SetSheetName("Sheet1", name); err != nil {
					return nil, err
				}
			}
		} else if _, err := f.NewSheet(name); err != nil {
			return nil, err
		}

		if err := writeSheet(f, name, sheet, headerStyle, moneyStyle, textStyle); err != nil {
			return nil, err
		}
	}
	success = true
	return f, nil
}

// writeSheet 写入单个工作表：表头、样式、数据行、列宽与冻结首行。
func writeSheet(f *excelize.File, name string, sheet Sheet, headerStyle, moneyStyle, textStyle int) error {
	cols := len(sheet.Columns)
	headerTexts := make([]string, cols)
	for c, col := range sheet.Columns {
		cell, err := excelize.CoordinatesToCellName(c+1, 1)
		if err != nil {
			return err
		}
		if err := f.SetCellValue(name, cell, col.Header); err != nil {
			return err
		}
		headerTexts[c] = col.Header
	}
	if cols > 0 {
		lastHeader, err := excelize.CoordinatesToCellName(cols, 1)
		if err != nil {
			return err
		}
		if err := f.SetCellStyle(name, "A1", lastHeader, headerStyle); err != nil {
			return err
		}
		if err := f.SetPanes(name, &excelize.Panes{
			Freeze:      true,
			YSplit:      1,
			TopLeftCell: "A2",
			ActivePane:  "bottomLeft",
		}); err != nil {
			return err
		}
	}

	// 记录每列最大展示宽度用于自动列宽估算。
	widths := make([]int, cols)
	for c, h := range headerTexts {
		widths[c] = displayWidth(h)
	}

	for r, row := range sheet.Rows {
		if len(row) > cols {
			return fmt.Errorf("excel: sheet %q row %d has %d cells, but only %d columns declared", name, r+1, len(row), cols)
		}
		for c := 0; c < cols; c++ {
			var v any
			if c < len(row) {
				v = row[c]
			}
			cell, err := excelize.CoordinatesToCellName(c+1, r+2)
			if err != nil {
				return err
			}
			if err := setCellValue(f, name, cell, v, moneyStyle); err != nil {
				return err
			}
			if sheet.Columns[c].Text {
				if err := f.SetCellStyle(name, cell, cell, textStyle); err != nil {
					return err
				}
			}
			if w := displayWidth(displayValue(v)); w > widths[c] {
				widths[c] = w
			}
		}
	}

	if cols > 0 {
		for c, col := range sheet.Columns {
			colName, err := excelize.ColumnNumberToName(c + 1)
			if err != nil {
				return err
			}
			width := col.Width
			if width <= 0 {
				width = autoWidth(widths[c])
			}
			if err := f.SetColWidth(name, colName, colName, width); err != nil {
				return err
			}
		}
	}
	return nil
}

// setCellValue 按值类型写入单元格，金额使用两位小数数值与格式。
func setCellValue(f *excelize.File, sheet, cell string, v any, moneyStyle int) error {
	switch x := v.(type) {
	case nil:
		return f.SetCellValue(sheet, cell, "")
	case Money:
		return setMoneyCell(f, sheet, cell, int64(x), moneyStyle)
	case *Money:
		if x == nil {
			return f.SetCellValue(sheet, cell, "")
		}
		return setMoneyCell(f, sheet, cell, int64(*x), moneyStyle)
	case *string:
		if x == nil {
			return f.SetCellValue(sheet, cell, "")
		}
		return f.SetCellValue(sheet, cell, *x)
	case time.Time:
		return f.SetCellValue(sheet, cell, FormatTime(x))
	case *time.Time:
		if x == nil {
			return f.SetCellValue(sheet, cell, "")
		}
		return f.SetCellValue(sheet, cell, FormatTime(*x))
	default:
		return f.SetCellValue(sheet, cell, v)
	}
}

// setMoneyCell 写入以分为单位的金额，转换为元并固定两位小数。
func setMoneyCell(f *excelize.File, sheet, cell string, cents int64, moneyStyle int) error {
	if err := f.SetCellFloat(sheet, cell, float64(cents)/100, moneyPrecision, 64); err != nil {
		return err
	}
	return f.SetCellStyle(sheet, cell, cell, moneyStyle)
}

// displayValue 返回用于列宽估算与测试的文本表示。
func displayValue(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case *string:
		if x == nil {
			return ""
		}
		return *x
	case Money:
		return formatMoney(int64(x))
	case *Money:
		if x == nil {
			return ""
		}
		return formatMoney(int64(*x))
	case time.Time:
		return FormatTime(x)
	case *time.Time:
		if x == nil {
			return ""
		}
		return FormatTime(*x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		return fmt.Sprint(x)
	}
}

func formatMoney(cents int64) string {
	return strconv.FormatFloat(float64(cents)/100, 'f', moneyPrecision, 64)
}

// autoWidth 根据展示宽度估算列宽并限制在合理区间。
func autoWidth(maxDisplayWidth int) float64 {
	width := float64(maxDisplayWidth) + 2
	if width < 10 {
		width = 10
	}
	if width > 50 {
		width = 50
	}
	return width
}

// displayWidth 估算字符串在 Excel 中的显示宽度：全角/CJK 按 2，其他按 1。
func displayWidth(s string) int {
	total := 0
	for _, r := range s {
		if r == '\n' || r == '\r' {
			continue
		}
		if isWideRune(r) {
			total += 2
		} else {
			total++
		}
	}
	return total
}

func isWideRune(r rune) bool {
	if r >= 0x1100 && (r <= 0x115F ||
		r == 0x2329 || r == 0x232A ||
		(r >= 0x2E80 && r <= 0xA4CF && r != 0x303F) ||
		(r >= 0xAC00 && r <= 0xD7A3) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0xFE30 && r <= 0xFE6F) ||
		(r >= 0xFF00 && r <= 0xFF60) ||
		(r >= 0xFFE0 && r <= 0xFFE6) ||
		(r >= 0x20000 && r <= 0x3FFFD)) {
		return true
	}
	return unicode.Is(unicode.Han, r)
}

// validateSheetName 校验 Excel 工作表名限制：非空、不超过 31 字符、不含非法字符。
func validateSheetName(name string) error {
	if name == "" {
		return errors.New("excel: sheet name is empty")
	}
	if len([]rune(name)) > 31 {
		return fmt.Errorf("excel: sheet name %q exceeds 31 characters", name)
	}
	if strings.ContainsAny(name, `[]:*?/\`) {
		return fmt.Errorf("excel: sheet name %q contains invalid characters", name)
	}
	return nil
}
