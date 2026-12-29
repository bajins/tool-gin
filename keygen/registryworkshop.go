// registryworkshop.go 实现 Registry Workshop 授权码生成：
// 将「用户名\n数量\n + 4 字节随机数」按 PKCS#1 v1.5 类型 1 填充后做 RSA 私钥运算（m^d mod n），
// 输出与模数等长的十六进制字符串，可被内置公钥还原校验。
package keygen

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
)

// ErrInvalidLicenseCount 表示许可证数量不在 1-500 的合法范围内。
var ErrInvalidLicenseCount = errors.New("invalid license count")

// registryWorkshopName 是写入授权码的用户名，与原脚本命令行调用时使用的固定值一致。
const registryWorkshopName = "woytu"

// registryBigInt 将十六进制字符串解析为大整数，仅用于初始化内置模数常量；
// 常量本身非法属于源码错误，直接 panic 暴露。
// hexStr 为待解析的十六进制字符串（不含 0x 前缀）。
func registryBigInt(hexStr string) *big.Int {
	v, ok := new(big.Int).SetString(hexStr, 16)
	if !ok {
		panic("keygen: invalid registry workshop constant: " + hexStr)
	}
	return v
}

var (
	// registryP、registryQ 是原脚本内置的 RSA 模数两个素数因子。
	registryP = registryBigInt("3862bf704e31d0962c0f27303efe8f5ba8d1edc08530351884522d3c1ddf289f")
	registryQ = registryBigInt("3cd9629192d2a4b0645103b892b32901801770269e10b00e562ec34d817bd0fd")

	// registryN 是 RSA 模数 n = p*q。
	registryN = new(big.Int).Mul(registryP, registryQ)
	// registryE 是 RSA 公钥指数 e = 65537。
	registryE = big.NewInt(65537)
	// registryPhi 是欧拉函数值 φ(n) = (p-1)*(q-1)。
	registryPhi = new(big.Int).Mul(
		new(big.Int).Sub(registryP, big.NewInt(1)),
		new(big.Int).Sub(registryQ, big.NewInt(1)),
	)
	// registryD 是 RSA 私钥指数 d = e^-1 mod φ(n)。
	registryD = new(big.Int).ModInverse(registryE, registryPhi)
)

// registryWorkshopCode 用指定用户名、许可证数量与 4 字节随机数生成 Registry Workshop 授权码。
// name 为写入授权信息的用户名；count 为许可证数量，必须在 1-500 之间；
// random 为追加到信息末尾的 4 字节随机数，由调用方注入以便确定性测试。
// 返回定长小写十六进制字符串，长度为模数字节数的两倍。
func registryWorkshopCode(name string, count int, random [4]byte) (string, error) {
	if count < 1 || count > 500 {
		return "", fmt.Errorf("%w: %d", ErrInvalidLicenseCount, count)
	}

	// 明文格式为「用户名\n数量\n」，随后追加 4 字节随机数。
	msg := []byte(fmt.Sprintf("%s\n%d\n", name, count))
	msg = append(msg, random[:]...)

	k := (registryN.BitLen() + 7) / 8
	// PKCS#1 v1.5 类型 1 填充至少需要 8 字节 0xff，明文超长时无法构造合法填充块。
	if len(msg) > k-11 {
		return "", fmt.Errorf("message too long: %d bytes", len(msg))
	}

	// 填充块：0x00 0x01 + 0xff×(k-3-len(msg)) + 0x00 + 明文。
	padded := make([]byte, 0, k)
	padded = append(padded, 0x00, 0x01)
	for i := 0; i < k-3-len(msg); i++ {
		padded = append(padded, 0xff)
	}
	padded = append(padded, 0x00)
	padded = append(padded, msg...)

	// RSA 私钥运算 c = m^d mod n，并按模数字节数左补零后编码为十六进制。
	m := new(big.Int).SetBytes(padded)
	c := new(big.Int).Exp(m, registryD, registryN)
	return hex.EncodeToString(c.FillBytes(make([]byte, k))), nil
}

// RegistryWorkshopCode 使用随机 4 字节为固定用户生成指定数量的 Registry Workshop 授权码。
// count 为许可证数量，必须在 1-500 之间，越界返回错误。
func RegistryWorkshopCode(count int) (string, error) {
	var random [4]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", fmt.Errorf("generate random bytes: %w", err)
	}
	return registryWorkshopCode(registryWorkshopName, count, random)
}
