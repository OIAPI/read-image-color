package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"image"
	_ "image/jpeg" // 支持 JPG
	_ "image/png"  // 支持 PNG
	"os"
	"sort"

	"github.com/nfnt/resize" // 图片缩放库
)

// HSV 颜色模型结构体（仅保留数值字段）

type HSV struct {
	H float64 // 色调（0-360°）
	S float64 // 饱和度（0-100%）
	V float64 // 亮度（0-100%）
}

// Stat 颜色统计结构体（无颜色名称，仅量化信息）
type Stat struct {
	Count        int     `json:"count"`         // 像素数量
	Ratio        float64 `json:"ratio"`         // 占比（%）
	RepresentRGB [3]int  `json:"represent_rgb"` // 代表RGB值
	RepresentHex string  `json:"represent_hex"` // 代表16进制码
	RepresentHSV HSV     `json:"represent_hsv"` // 代表HSV值
}

// Result 输出结构体（无颜色名称，仅量化结果）
type Result struct {
	ImagePath   string `json:"image_path"`   // 图片路径
	ProcessSize int    `json:"process_size"` // 处理尺寸（N x N）
	TotalPixel  int    `json:"total_pixel"`  // 总像素数
	AvgRGB      [3]int `json:"avg_rgb"`      // 整体平均RGB
	AvgHex      string `json:"avg_hex"`      // 整体平均16进制
	AvgHSV      HSV    `json:"avg_hsv"`      // 整体平均HSV
	MainStats   []Stat `json:"main_stats"`   // 核心颜色统计（最多8种，占比≥3%）
}

// RGBToHex：RGB转16进制（如 [255,127,0] → #FF7F00）
func RGBToHex(rgb [3]int) string {
	// 确保RGB值在0-255范围内
	for i := 0; i < 3; i++ {
		if rgb[i] < 0 {
			rgb[i] = 0
		} else if rgb[i] > 255 {
			rgb[i] = 255
		}
	}
	return fmt.Sprintf("#%02X%02X%02X", rgb[0], rgb[1], rgb[2])
}

// RGBToHSV：RGB转HSV（数值标准化）
func RGBToHSV(r, g, b int) HSV {
	rf := float64(r) / 255.0
	gf := float64(g) / 255.0
	bf := float64(b) / 255.0

	maxVal := max3f(rf, gf, bf)
	minVal := min3f(rf, gf, bf)
	delta := maxVal - minVal

	var h, s, v float64

	// 亮度V（0-100%）
	v = maxVal * 100.0

	// 无色彩差异（灰/黑/白）
	if maxVal == 0 || delta == 0 {
		s = 0.0
		h = 0.0
		return HSV{H: h, S: s, V: v}
	}

	// 饱和度S（0-100%）
	s = (delta / maxVal) * 100.0

	// 色调H（0-360°）
	switch maxVal {
	case rf:
		h = 60.0 * (((gf - bf) / delta) + 6)
	case gf:
		h = 60.0 * (((bf - rf) / delta) + 2)
	case bf:
		h = 60.0 * (((rf - gf) / delta) + 4)
	}

	// 确保H在0-360范围内
	if h < 0 {
		h += 360.0
	}

	return HSV{H: h, S: s, V: v}
}

// GetImageData：读取图片并提取RGB+HSV数据
func GetImageData(imgPath string) ([][3]int, []HSV, uint, error) {
	// 校验文件存在
	if _, err := os.Stat(imgPath); err != nil {
		return nil, nil, 0, fmt.Errorf("图片不存在：%s", imgPath)
	}

	// 打开并解码图片
	file, err := os.Open(imgPath)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("打开失败：%w", err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			fmt.Printf("⚠️  关闭图片文件时警告：%v\n", closeErr)
		}
	}()

	img, imgFormat, err := image.Decode(file)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("不支持的格式（仅PNG/JPG），检测到：%s", imgFormat)
	}

	// 智能缩放（20x20，平衡精度与速度）
	imgBounds := img.Bounds()
	imgW, imgH := imgBounds.Max.X, imgBounds.Max.Y
	scaleSize := uint(20)
	if imgW <= 250 && imgH <= 250 {
		scaleSize = uint(imgW)
		if uint(imgH) < scaleSize {
			scaleSize = uint(imgH)
		}
	}
	resizedImg := resize.Resize(scaleSize, scaleSize, img, resize.Lanczos3)

	// 提取RGB和HSV数组
	var rgbArr [][3]int
	var hsvArr []HSV
	bounds := resizedImg.Bounds()
	for y := 0; y < bounds.Max.Y; y++ {
		for x := 0; x < bounds.Max.X; x++ {
			r, g, b, _ := resizedImg.At(x, y).RGBA()
			r8, g8, b8 := int(r>>8), int(g>>8), int(b>>8)
			rgbArr = append(rgbArr, [3]int{r8, g8, b8})
			hsvArr = append(hsvArr, RGBToHSV(r8, g8, b8))
		}
	}

	return rgbArr, hsvArr, scaleSize, nil
}

// GetMainStats：提取核心颜色统计（按HSV聚类，无名称分类）
func GetMainStats(rgbArr [][3]int, hsvArr []HSV) ([]Stat, [3]int, string, HSV) {
	total := len(rgbArr)
	if total == 0 || len(hsvArr) != total {
		defaultRGB := [3]int{0, 0, 0}
		return nil, defaultRGB, RGBToHex(defaultRGB), HSV{}
	}

	// 按HSV近似聚类（简化：按Hue区间聚类，每15°一个区间，共24类）
	type tempStat struct {
		count int
		sumR  int
		sumG  int
		sumB  int
		sumH  float64
		sumS  float64
		sumV  float64
	}
	// 用Hue区间作为key（0-15°,15-30°,...345-360°），共24个区间
	statMap := make(map[int]tempStat)
	overallSumR, overallSumG, overallSumB := 0, 0, 0
	overallSumH, overallSumS, overallSumV := 0.0, 0.0, 0.0

	// 遍历像素统计
	for i := 0; i < total; i++ {
		rgb := rgbArr[i]
		hsv := hsvArr[i]

		// 累计整体平均值
		overallSumR += rgb[0]
		overallSumG += rgb[1]
		overallSumB += rgb[2]
		overallSumH += hsv.H
		overallSumS += hsv.S
		overallSumV += hsv.V

		// 计算当前像素的Hue区间（15°为步长，0→0-15°,1→15-30°,...23→345-360°）
		hueKey := int(hsv.H / 15)
		if hueKey >= 24 { // 处理345-360°（hueKey=24时归为23）
			hueKey = 23
		}

		// 更新对应区间的统计
		temp := statMap[hueKey]
		temp.count++
		temp.sumR += rgb[0]
		temp.sumG += rgb[1]
		temp.sumB += rgb[2]
		temp.sumH += hsv.H
		temp.sumS += hsv.S
		temp.sumV += hsv.V
		statMap[hueKey] = temp
	}

	// 计算整体平均RGB、HEX、HSV
	avgRGB := [3]int{
		overallSumR / total,
		overallSumG / total,
		overallSumB / total,
	}
	avgHex := RGBToHex(avgRGB)
	avgHSV := HSV{
		H: round1(overallSumH / float64(total)),
		S: round1(overallSumS / float64(total)),
		V: round1(overallSumV / float64(total)),
	}

	// 转换为Stat结构体，过滤低占比（≥3%）
	var mainStats []Stat
	for _, temp := range statMap {
		ratio := float64(temp.count) / float64(total) * 100.0
		if ratio < 3.0 {
			continue
		}

		// 计算该区间的代表值（平均值）
		repRGB := [3]int{
			temp.sumR / temp.count,
			temp.sumG / temp.count,
			temp.sumB / temp.count,
		}
		repHex := RGBToHex(repRGB)
		repHSV := HSV{
			H: round1(temp.sumH / float64(temp.count)),
			S: round1(temp.sumS / float64(temp.count)),
			V: round1(temp.sumV / float64(temp.count)),
		}

		mainStats = append(mainStats, Stat{
			Count:        temp.count,
			Ratio:        round1(ratio),
			RepresentRGB: repRGB,
			RepresentHex: repHex,
			RepresentHSV: repHSV,
		})
	}

	// 按占比降序排序，最多保留8种
	sort.Slice(mainStats, func(i, j int) bool {
		return mainStats[i].Ratio > mainStats[j].Ratio
	})
	if len(mainStats) > 8 {
		mainStats = mainStats[:8]
	}

	return mainStats, avgRGB, avgHex, avgHSV
}

// round1：保留1位小数（四舍五入）
func round1(num float64) float64 {
	return float64(int(num*10+0.5)) / 10
}

// max3f：计算3个float64的最大值
func max3f(a, b, c float64) float64 {
	maxVal := a
	if b > maxVal {
		maxVal = b
	}
	if c > maxVal {
		maxVal = c
	}
	return maxVal
}

// min3f：计算3个float64的最小值
func min3f(a, b, c float64) float64 {
	minVal := a
	if b < minVal {
		minVal = b
	}
	if c < minVal {
		minVal = c
	}
	return minVal
}

func main() {
	// 命令行参数定义
	var (
		imgPath      string // 图片路径（必填）
		scaleSize    uint   // 手动缩放尺寸（可选）
		outputFormat string // 输出格式（human/json）
	)
	flag.StringVar(&imgPath, "path", "", "图片路径（必填，示例：./test.jpg）")
	flag.UintVar(&scaleSize, "scale", 0, "手动缩放尺寸（可选，如20=20x20，建议15-30）")
	flag.StringVar(&outputFormat, "format", "human", "输出格式：human（友好阅读）/json（标准JSON）")

	// 自定义帮助信息
	flag.Usage = func() {
		fmt.Println("图片颜色数值化统计工具（仅输出RGB/HEX/HSV量化结果）")
		fmt.Println("用法：go run main.go -path 图片路径 [选项]")
		fmt.Println("选项：")
		flag.PrintDefaults()
		fmt.Println("\n示例：")
		fmt.Println("  1. 友好模式：go run main.go -path ./sunset.jpg")
		fmt.Println("  2. JSON模式：go run main.go -path ./sky.jpg -format json -scale 20")
	}
	flag.Parse()

	// 参数校验
	if imgPath == "" {
		fmt.Println("❌ 错误：请通过 -path 参数指定图片路径（如 -path ./test.png）")
		flag.Usage()
		os.Exit(1)
	}
	if outputFormat != "human" && outputFormat != "json" {
		fmt.Printf("❌ 错误：-format 仅支持 human 或 json，当前输入：%s\n", outputFormat)
		os.Exit(1)
	}
	if scaleSize > 50 {
		fmt.Println("❌ 错误：-scale 最大值为50（过大影响处理速度）")
		os.Exit(1)
	}

	// 读取图片数据
	rgbArr, hsvArr, autoScale, err := GetImageData(imgPath)
	if err != nil {
		fmt.Printf("❌ 图片处理失败：%v\n", err)
		os.Exit(1)
	}

	// 手动缩放尺寸覆盖（若指定）
	if scaleSize > 0 && scaleSize != autoScale {
		file, err := os.Open(imgPath)
		if err != nil {
			fmt.Printf("❌ 重新打开图片失败：%v\n", err)
			os.Exit(1)
		}
		defer func() {
			if closeErr := file.Close(); closeErr != nil {
				fmt.Printf("⚠️  关闭图片文件时警告：%v\n", closeErr)
			}
		}()

		img, _, err := image.Decode(file)
		if err != nil {
			fmt.Printf("❌ 重新解码图片失败：%v\n", err)
			os.Exit(1)
		}
		resizedImg := resize.Resize(scaleSize, scaleSize, img, resize.Lanczos3)

		// 重新提取数据
		rgbArr, hsvArr = nil, nil
		bounds := resizedImg.Bounds()
		for y := 0; y < bounds.Max.Y; y++ {
			for x := 0; x < bounds.Max.X; x++ {
				r, g, b, _ := resizedImg.At(x, y).RGBA()
				r8, g8, b8 := int(r>>8), int(g>>8), int(b>>8)
				rgbArr = append(rgbArr, [3]int{r8, g8, b8})
				hsvArr = append(hsvArr, RGBToHSV(r8, g8, b8))
			}
		}
		autoScale = scaleSize
	}

	// 提取核心统计结果
	mainStats, avgRGB, avgHex, avgHSV := GetMainStats(rgbArr, hsvArr)

	// 构建输出结果
	result := Result{
		ImagePath:   imgPath,
		ProcessSize: int(autoScale),
		TotalPixel:  len(rgbArr),
		AvgRGB:      avgRGB,
		AvgHex:      avgHex,
		AvgHSV:      avgHSV,
		MainStats:   mainStats,
	}

	// 输出
	if outputFormat == "json" {
		jsonData, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			fmt.Printf("❌ JSON序列化失败：%v\n", err)
			os.Exit(1)
		}
		fmt.Println(string(jsonData))
	} else {
		// 友好阅读模式：仅展示量化数据（RGB/HEX/HSV/占比），无任何颜色名称
		fmt.Println("======================================")
		fmt.Printf("📷 图片路径：%s\n", result.ImagePath)
		fmt.Printf("🖼️  处理尺寸：%dx%d 像素（总像素：%d）\n",
			result.ProcessSize, result.ProcessSize, result.TotalPixel)
		fmt.Println("🎯 整体平均数据：")
		fmt.Printf("   - 平均RGB：[%d, %d, %d]\n",
			result.AvgRGB[0], result.AvgRGB[1], result.AvgRGB[2])
		fmt.Printf("   - 平均HEX：%s\n", result.AvgHex)
		fmt.Printf("   - 平均HSV：[H:%.1f°, S:%.1f%%, V:%.1f%%]\n",
			result.AvgHSV.H, result.AvgHSV.S, result.AvgHSV.V)

		// 输出核心统计列表（按占比排序，无颜色名称）
		if len(result.MainStats) > 0 {
			fmt.Printf("\n🏆 核心颜色统计（共 %d 种，占比≥3%%）：\n", len(result.MainStats))
			for i, stat := range result.MainStats {
				fmt.Printf("  %d. 占比：%.1f%% | 像素数：%d | RGB：[%d,%d,%d] | HEX：%s | HSV：[H:%.1f°, S:%.1f%%, V:%.1f%%]\n",
					i+1, stat.Ratio, stat.Count,
					stat.RepresentRGB[0], stat.RepresentRGB[1], stat.RepresentRGB[2],
					stat.RepresentHex,
					stat.RepresentHSV.H, stat.RepresentHSV.S, stat.RepresentHSV.V)
			}
		} else {
			fmt.Println("\n⚠️  未检测到占比≥3%的核心颜色（所有颜色占比均较低）")
		}
		fmt.Println("======================================")
	}
}
