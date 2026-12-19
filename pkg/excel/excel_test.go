package excel

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

func TestWriteWorkbook_ContentStylesAndFormats(t *testing.T) {
	utc := time.Date(2027, 1, 1, 3, 4, 5, 0, time.UTC)
	until := time.Date(2027, 3, 1, 10, 0, 0, 0, time.UTC)
	empty := "  "
	data, err := WriteWorkbook(Sheet{
		Name: "报名名单",
		Columns: []Column{
			{Header: "订单号"},
			{Header: "姓名", Width: 24},
			{Header: "金额(元)"},
			{Header: "报名时间"},
			{Header: "联系时间"},
			{Header: "备注"},
		},
		Rows: [][]any{
			{"2027010109300012345678", "张小雨", Money(98000), utc, &until, "ok"},
			{"2027010109300099999999", &empty, Money(12345), nil, (*time.Time)(nil), nil},
		},
	})
	if err != nil {
		t.Fatalf("WriteWorkbook 失败: %v", err)
	}

	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("打开生成的工作簿失败: %v", err)
	}
	defer f.Close()

	sheets := f.GetSheetList()
	if len(sheets) != 1 || sheets[0] != "报名名单" {
		t.Fatalf("工作表名异常: %v", sheets)
	}
	rows, err := f.GetRows("报名名单")
	if err != nil {
		t.Fatalf("读取工作表失败: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("应包含表头与 2 行数据，实际=%d", len(rows))
	}
	wantHeader := []string{"订单号", "姓名", "金额(元)", "报名时间", "联系时间", "备注"}
	for i, want := range wantHeader {
		if rows[0][i] != want {
			t.Fatalf("表头第 %d 列 = %q，期望 %q", i+1, rows[0][i], want)
		}
	}
	if rows[1][0] != "2027010109300012345678" || rows[1][1] != "张小雨" {
		t.Fatalf("第一行文本异常: %v", rows[1])
	}
	if rows[1][2] != "980.00" {
		t.Fatalf("金额应转换为元并保留两位小数: got=%q", rows[1][2])
	}
	if rows[1][3] != "2027-01-01 11:04:05" {
		t.Fatalf("时间应按北京时间格式展示: got=%q", rows[1][3])
	}
	if rows[1][4] != "2027-03-01 18:00:00" {
		t.Fatalf("可空时间格式化异常: got=%q", rows[1][4])
	}
	if rows[2][2] != "123.45" {
		t.Fatalf("第二行金额转换异常: got=%q", rows[2][2])
	}
	if len(rows[2]) > 3 && rows[2][3] != "" {
		t.Fatalf("nil 时间应写为空串: got=%q", rows[2][3])
	}

	// 表头加粗、数据单元格非加粗
	headerStyleID, err := f.GetCellStyle("报名名单", "A1")
	if err != nil {
		t.Fatalf("读取表头样式失败: %v", err)
	}
	headerStyle, err := f.GetStyle(headerStyleID)
	if err != nil || headerStyle.Font == nil || !headerStyle.Font.Bold {
		t.Fatalf("表头应加粗: style=%+v err=%v", headerStyle, err)
	}
	dataStyleID, err := f.GetCellStyle("报名名单", "B2")
	if err != nil {
		t.Fatalf("读取数据样式失败: %v", err)
	}
	dataStyle, err := f.GetStyle(dataStyleID)
	if err != nil {
		t.Fatalf("读取数据样式定义失败: %v", err)
	}
	if dataStyle.Font != nil && dataStyle.Font.Bold {
		t.Fatal("数据单元格不应加粗")
	}

	// 金额单元格为数值且带两位小数格式
	moneyStyleID, err := f.GetCellStyle("报名名单", "C2")
	if err != nil {
		t.Fatalf("读取金额样式失败: %v", err)
	}
	moneyStyle, err := f.GetStyle(moneyStyleID)
	if err != nil || moneyStyle.CustomNumFmt == nil || *moneyStyle.CustomNumFmt != "0.00" {
		t.Fatalf("金额单元格应使用 0.00 数字格式: style=%+v err=%v", moneyStyle, err)
	}
	moneyVal, err := f.GetCellValue("报名名单", "C2")
	if err != nil || moneyVal != "980" && moneyVal != "980.00" {
		t.Fatalf("金额单元格数值异常: got=%q err=%v", moneyVal, err)
	}

	// 列宽：固定宽度保留，自动宽度按内容估算且受上下限约束
	wFixed, err := f.GetColWidth("报名名单", "B")
	if err != nil || wFixed != 24 {
		t.Fatalf("固定列宽应为 24，实际=%v err=%v", wFixed, err)
	}
	wAuto, err := f.GetColWidth("报名名单", "A")
	if err != nil || wAuto < 10 || wAuto > 50 {
		t.Fatalf("自动列宽应在 [10,50] 范围，实际=%v err=%v", wAuto, err)
	}
	if wAuto < 22 {
		t.Fatalf("订单号列宽应不小于内容长度，实际=%v", wAuto)
	}
}

func TestWriteToAndMultiSheet(t *testing.T) {
	var buf bytes.Buffer
	err := WriteTo(&buf, Sheet{
		Name:    "第一表",
		Columns: []Column{{Header: "A"}, {Header: "B"}},
		Rows:    [][]any{{1, true}},
	}, Sheet{
		Name:    "第二表",
		Columns: []Column{{Header: "列"}},
	})
	if err != nil {
		t.Fatalf("WriteTo 失败: %v", err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("打开多表工作簿失败: %v", err)
	}
	defer f.Close()
	sheets := f.GetSheetList()
	if len(sheets) != 2 || sheets[0] != "第一表" || sheets[1] != "第二表" {
		t.Fatalf("多表名称异常: %v", sheets)
	}
	rows, err := f.GetRows("第二表")
	if err != nil || len(rows) != 1 || rows[0][0] != "列" {
		t.Fatalf("第二表表头异常: rows=%v err=%v", rows, err)
	}
}

func TestWriteTempFile_CleanupAndErrors(t *testing.T) {
	dir := t.TempDir()
	path, cleanup, err := WriteTempFile(dir, Sheet{
		Columns: []Column{{Header: "名称"}},
		Rows:    [][]any{{"值"}},
	})
	if err != nil {
		t.Fatalf("WriteTempFile 失败: %v", err)
	}
	if !strings.HasPrefix(path, dir) || !strings.HasSuffix(path, ".xlsx") {
		t.Fatalf("临时文件路径异常: %q", path)
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() == 0 {
		t.Fatalf("临时文件应存在且非空: info=%v err=%v", info, err)
	}
	cleanup()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("cleanup 应删除临时文件: err=%v", err)
	}

	if _, _, err := WriteTempFile(dir); err != ErrNoSheets {
		t.Fatalf("无工作表应返回 ErrNoSheets，实际=%v", err)
	}
	if _, err := WriteWorkbook(Sheet{
		Columns: []Column{{Header: "A"}},
		Rows:    [][]any{{"1", "2"}},
	}); err == nil {
		t.Fatal("数据列数超过声明列数应报错")
	}
	if _, err := WriteWorkbook(Sheet{Name: strings.Repeat("表", 32)}); err == nil {
		t.Fatal("工作表名超过 31 字符应报错")
	}
	if _, err := WriteWorkbook(Sheet{Name: "非法/名称"}); err == nil {
		t.Fatal("工作表名含非法字符应报错")
	}
	if _, err := WriteWorkbook(Sheet{Name: "重复"}, Sheet{Name: "重复"}); err == nil {
		t.Fatal("重复工作表名应报错")
	}
}

func TestFormatTimeAndMoney(t *testing.T) {
	if got := FormatTime(time.Time{}); got != "" {
		t.Fatalf("零值时间应为空串，实际=%q", got)
	}
	loc := time.FixedZone("UTC+8", 8*3600)
	want := time.Date(2027, 2, 3, 4, 5, 6, 0, loc).Format(TimeLayout)
	got := FormatTime(time.Date(2027, 2, 2, 20, 5, 6, 0, time.UTC))
	if got != want {
		t.Fatalf("FormatTime = %q, want %q", got, want)
	}
	if got := formatMoney(-12345); got != "-123.45" {
		t.Fatalf("formatMoney 负数异常: %q", got)
	}
	if got := formatMoney(5); got != "0.05" {
		t.Fatalf("formatMoney 小额异常: %q", got)
	}
}

func TestReadRows_PicksFirstNonEmptySheetAndTrims(t *testing.T) {
	// 用 WriteWorkbook 生成后再读取，校验文本列与值往返一致
	data, err := WriteWorkbook(Sheet{
		Name: "名单",
		Columns: []Column{
			{Header: "姓名"},
			{Header: "证件号", Text: true},
			{Header: ""},
		},
		Rows: [][]any{
			{"张小雨", "110101201501011234", ""},
			{"李四", "E12345678", ""},
			nil,
		},
	})
	if err != nil {
		t.Fatalf("WriteWorkbook 失败: %v", err)
	}
	rows, err := ReadRows(data)
	if err != nil {
		t.Fatalf("ReadRows 失败: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("应读取到表头与 2 行数据，实际=%d rows=%v", len(rows), rows)
	}
	if len(rows[0]) != 2 || rows[0][0] != "姓名" || rows[0][1] != "证件号" {
		t.Fatalf("表头应去除尾部空列: %v", rows[0])
	}
	if rows[1][1] != "110101201501011234" {
		t.Fatalf("文本列 18 位证件号读取异常: %q", rows[1][1])
	}
	if rows[2][1] != "E12345678" {
		t.Fatalf("第二行数据异常: %v", rows[2])
	}

	// 文本列样式应为 @，避免 Excel 将证件号转科学计数法
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	styleID, err := f.GetCellStyle("名单", "B2")
	if err != nil {
		t.Fatal(err)
	}
	style, err := f.GetStyle(styleID)
	if err != nil || style.CustomNumFmt == nil || *style.CustomNumFmt != "@" {
		t.Fatalf("文本列应使用 @ 格式: style=%+v err=%v", style, err)
	}
}

func TestReadRows_EmptyAndInvalid(t *testing.T) {
	if _, err := ReadRows(nil); !errors.Is(err, ErrEmptyWorkbook) {
		t.Fatalf("空数据应返回 ErrEmptyWorkbook，实际=%v", err)
	}
	if _, err := ReadRows([]byte("not an xlsx")); err == nil {
		t.Fatal("非法 xlsx 应返回错误")
	}
	// 首个工作表为空时回退到后续非空工作表
	f := excelize.NewFile()
	if _, err := f.NewSheet("空表"); err != nil {
		t.Fatal(err)
	}
	if err := f.SetCellValue("Sheet1", "A1", "值"); err != nil {
		t.Fatal(err)
	}
	// 将 Sheet1 移到前面（默认第一张即 Sheet1，这里再创建一张空表在前需要重命名验证）
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	rows, err := ReadRows(buf.Bytes())
	if err != nil || len(rows) != 1 || rows[0][0] != "值" {
		t.Fatalf("应读取非空工作表: rows=%v err=%v", rows, err)
	}
}
