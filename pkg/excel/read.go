package excel

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"github.com/xuri/excelize/v2"
)

// ErrEmptyWorkbook 表示工作簿没有可读取的工作表或所有工作表均为空。
var ErrEmptyWorkbook = errors.New("excel: workbook has no data")

// ReadRows 读取 xlsx 字节中第一个非空工作表的所有行文本。
// 返回结果保留原始行列顺序，仅去除行尾空白单元格与末尾连续空行；
// 单元格按 Excel 展示文本返回（长数字应从文本列读取，避免精度丢失）。
func ReadRows(data []byte) ([][]string, error) {
	if len(data) == 0 {
		return nil, ErrEmptyWorkbook
	}
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("excel: open workbook: %w", err)
	}
	defer f.Close()

	for _, sheet := range f.GetSheetList() {
		rows, err := f.GetRows(sheet)
		if err != nil {
			return nil, fmt.Errorf("excel: read sheet %q: %w", sheet, err)
		}
		cleaned := trimEmptyRows(rows)
		if len(cleaned) > 0 {
			return cleaned, nil
		}
	}
	return nil, ErrEmptyWorkbook
}

// trimEmptyRows 去除每个行尾的空单元格，并去掉末尾全空行。
func trimEmptyRows(rows [][]string) [][]string {
	out := make([][]string, 0, len(rows))
	for _, row := range rows {
		end := len(row)
		for end > 0 && strings.TrimSpace(row[end-1]) == "" {
			end--
		}
		if end == 0 {
			out = append(out, nil)
			continue
		}
		out = append(out, append([]string(nil), row[:end]...))
	}
	for len(out) > 0 && isEmptyRow(out[len(out)-1]) {
		out = out[:len(out)-1]
	}
	return out
}

func isEmptyRow(row []string) bool {
	for _, cell := range row {
		if strings.TrimSpace(cell) != "" {
			return false
		}
	}
	return true
}
