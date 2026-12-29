// moba.go 实现 MobaXterm 授权文件生成：
// 按版本号拼装许可字符串，经滚动异或加密后做变体 Base64 编码，再以 Store 方式打包为内含 Pro.key 的 zip 字节。
package keygen

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
)

// variantBase64Table 是 MobaXterm 使用的变体 Base64 字母表，与标准表一致。
const variantBase64Table = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/="

// variantBase64Reverse 是 variantBase64Table 的反向查找表，未定义的字节位置为 -1。
var variantBase64Reverse = func() [256]int8 {
	var table [256]int8
	for i := range table {
		table[i] = -1
	}
	for i := range len(variantBase64Table) {
		table[variantBase64Table[i]] = int8(i)
	}
	return table
}()

// variantBase64Encode 将字节按小端分组编码为变体 Base64 字符串：
// 每 3 字节拼成 24 位小端整数并输出 4 个字符，余 1 字节输出 2 个字符，余 2 字节输出 3 个字符，不补 '='。
// data 为待编码的原始字节。
func variantBase64Encode(data []byte) string {
	var sb strings.Builder
	sb.Grow((len(data)*4 + 2) / 3)

	// 完整 3 字节块：低 6 位在前，依次取 4 组 6 位。
	for i := 0; i+3 <= len(data); i += 3 {
		v := uint32(data[i]) | uint32(data[i+1])<<8 | uint32(data[i+2])<<16
		sb.WriteByte(variantBase64Table[v&0x3f])
		sb.WriteByte(variantBase64Table[(v>>6)&0x3f])
		sb.WriteByte(variantBase64Table[(v>>12)&0x3f])
		sb.WriteByte(variantBase64Table[(v>>18)&0x3f])
	}

	// 尾部不足 3 字节的残余按同样的小端顺序输出，不做填充。
	switch len(data) % 3 {
	case 1:
		v := uint32(data[len(data)-1])
		sb.WriteByte(variantBase64Table[v&0x3f])
		sb.WriteByte(variantBase64Table[(v>>6)&0x3f])
	case 2:
		v := uint32(data[len(data)-2]) | uint32(data[len(data)-1])<<8
		sb.WriteByte(variantBase64Table[v&0x3f])
		sb.WriteByte(variantBase64Table[(v>>6)&0x3f])
		sb.WriteByte(variantBase64Table[(v>>12)&0x3f])
	}
	return sb.String()
}

// variantBase64Decode 将变体 Base64 字符串解码回原始字节，是 variantBase64Encode 的逆过程。
// s 为待解码的字符串；长度余 1 或含非法字符时返回错误。
func variantBase64Decode(s string) ([]byte, error) {
	out := make([]byte, 0, len(s)*3/4)

	// 每 4 个字符还原 3 字节，尾部 2/3 个字符分别还原 1/2 字节。
	for i := 0; i < len(s); i += 4 {
		n := min(4, len(s)-i)
		if n == 1 {
			return nil, fmt.Errorf("invalid variant base64 length: %d", len(s))
		}
		var v uint32
		for j := range n {
			idx := variantBase64Reverse[s[i+j]]
			if idx < 0 {
				return nil, fmt.Errorf("invalid variant base64 character: %q", s[i+j])
			}
			v |= uint32(idx) << (6 * j)
		}
		switch n {
		case 4:
			out = append(out, byte(v), byte(v>>8), byte(v>>16))
		case 3:
			out = append(out, byte(v), byte(v>>8))
		case 2:
			out = append(out, byte(v))
		}
	}
	return out, nil
}

// encryptBytes 使用滚动密钥对字节序列做异或加密：
// 每字节先与 key 的第 8-15 位异或，再用输出字节与当前 key 的按位与结果（强制置入 0x482D 标志位）更新 key。
// key 为初始密钥；bs 为待加密的明文字节，返回同长度的密文字节。
func encryptBytes(key int, bs []byte) []byte {
	out := make([]byte, len(bs))
	for i, b := range bs {
		out[i] = b ^ byte((key>>8)&0xff)
		key = int(out[i])&key | 0x482D
	}
	return out
}

// mobaLicense 拼装 MobaXterm 许可字符串，固定专业版（类型 1）、用户名 woytu、数量 1。
// major 为主版本号；minor 为次版本号。
func mobaLicense(major, minor int) string {
	return fmt.Sprintf("%d#%s|%d%d#%d#%d3%d6%d#%d#%d#%d#",
		1, "woytu", major, minor, 1, major, minor, minor, 0, 0, 0)
}

// MobaXtermLicense 为指定版本生成 MobaXterm 授权文件（Custom.mxtpro 的 zip 内容）。
// major 为主版本号；minor 为次版本号，二者均不能为负数。
// 返回内存中构建的 zip 字节，内含以 Store 方式写入的 Pro.key 条目。
func MobaXtermLicense(major, minor int) ([]byte, error) {
	if major < 0 || minor < 0 {
		return nil, fmt.Errorf("version cannot be negative: %d.%d", major, minor)
	}

	proKey := variantBase64Encode(encryptBytes(0x787, []byte(mobaLicense(major, minor))))

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	// 使用 Store 方式（不压缩）写入 Pro.key 条目。
	w, err := zw.CreateHeader(&zip.FileHeader{Name: "Pro.key", Method: zip.Store})
	if err != nil {
		return nil, err
	}
	if _, err := w.Write([]byte(proKey)); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
