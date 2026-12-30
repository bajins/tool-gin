// charles.go 实现 Charles 注册码生成：
// 将用户名经空白归一化、长度前缀与 RC5-32/12 加密后折叠为 32 位前缀，
// 再与随机后缀拼装成待解密数据块，输出「校验字节 + 解密结果」的 18 位小写十六进制注册码。
package keygen

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"math/big"
	"math/bits"
	"strings"
)

const (
	// charlesRC5KeyName 是计算用户名前缀时使用的 RC5 密钥。
	charlesRC5KeyName uint64 = 0x7a21c951691cd470
	// charlesRC5KeyKey 是生成注册码主体时使用的 RC5 密钥。
	charlesRC5KeyKey uint64 = 0xb4f0e0ccec0eafad
	// charlesNamePrefix 是与用户名前缀异或的固定盐值。
	charlesNamePrefix uint32 = 0x54882f8a
	// charlesRounds 是 RC5-32/12 的轮数。
	charlesRounds = 12
)

// charlesSpaceReplacer 将源算法认定的 Unicode 空白统一替换为 ASCII 空格。
var charlesSpaceReplacer = strings.NewReplacer(
	"\u00a0", " ",
	"\u1680", " ",
	"\u180e", " ",
	"\u2000", " ",
	"\u200a", " ",
	"\u202f", " ",
	"\u205f", " ",
	"\u3000", " ",
)

// charlesRC5 保存 RC5-32/12 的密钥表，可对 64 位块执行加解密。
type charlesRC5 struct {
	s [26]uint32
}

// newCharlesRC5 用 64 位密钥扩展出 RC5-32/12 的密钥表。
// key 为 64 位密钥，低 32 位对应 l[0]，高 32 位对应 l[1]。
func newCharlesRC5(key uint64) *charlesRC5 {
	c := &charlesRC5{}
	l := [2]uint32{uint32(key), uint32(key >> 32)}
	c.s[0] = 0xb7e15163
	for i := 1; i < len(c.s); i++ {
		c.s[i] = c.s[i-1] + 0x9e3779b9
	}

	// RC5 密钥扩展混合阶段：A、B 与 s、l 交叉累加并循环左移。
	var a, b uint32
	i, j := 0, 0
	for range 3 * len(c.s) {
		a = bits.RotateLeft32(c.s[i]+a+b, 3)
		c.s[i] = a
		b = bits.RotateLeft32(l[j]+a+b, int(a+b))
		l[j] = b
		i = (i + 1) % len(c.s)
		j = (j + 1) % len(l)
	}
	return c
}

// encrypt 用 RC5-32/12 加密一个 64 位块，低 32 位为 A、高 32 位为 B。
// in 为待加密的 64 位块，返回加密后的 64 位块。
func (c *charlesRC5) encrypt(in uint64) uint64 {
	a := uint32(in) + c.s[0]
	b := uint32(in>>32) + c.s[1]
	for i := 1; i <= charlesRounds; i++ {
		a = bits.RotateLeft32(a^b, int(b)) + c.s[2*i]
		b = bits.RotateLeft32(b^a, int(a)) + c.s[2*i+1]
	}
	return uint64(a) | uint64(b)<<32
}

// decrypt 用 RC5-32/12 解密一个 64 位块，低 32 位为 A、高 32 位为 B。
// in 为待解密的 64 位块，返回解密后的 64 位块。
func (c *charlesRC5) decrypt(in uint64) uint64 {
	a := uint32(in)
	b := uint32(in >> 32)
	for i := charlesRounds; i >= 1; i-- {
		b = bits.RotateLeft32(b-c.s[2*i+1], -int(a)) ^ a
		a = bits.RotateLeft32(a-c.s[2*i], -int(b)) ^ b
	}
	b -= c.s[1]
	a -= c.s[0]
	return uint64(a) | uint64(b)<<32
}

// charlesCalcPrefix 计算用户名对应的 32 位前缀：空白替换后按「4 字节大端长度 + UTF-8 字节」
// 组成数据，经 RC5 按 8 字节块加密，再逐字节异或并循环左移折叠为一个 32 位值。
// name 为用户名，返回折叠后的 32 位前缀。
func charlesCalcPrefix(name string) uint32 {
	b := []byte(charlesSpaceReplacer.Replace(name))
	n := len(b) + 4
	padded := n + (8-n%8)%8
	in := make([]byte, padded)
	binary.BigEndian.PutUint32(in, uint32(len(b)))
	copy(in[4:], b)

	c := newCharlesRC5(charlesRC5KeyName)
	out := make([]byte, padded)
	for off := 0; off < padded; off += 8 {
		block := binary.BigEndian.Uint64(in[off : off+8])
		binary.BigEndian.PutUint64(out[off:off+8], c.encrypt(block))
	}

	var v uint32
	for _, x := range out {
		// 源算法把字节按有符号数参与异或（≥0x80 时符号扩展高 24 位），再循环左移 3 位累加。
		v = bits.RotateLeft32(v^uint32(int32(int8(x))), 3)
	}
	return v
}

// charlesXor 将 64 位值的 8 个字节依次异或为一个字节。
// n 为待折叠的 64 位值，返回 8 个字节的异或结果。
func charlesXor(n uint64) byte {
	var out byte
	for shift := 56; shift >= 0; shift -= 8 {
		out ^= byte(n >> uint(shift))
	}
	return out
}

// charlesKey 用指定用户名与随机后缀生成 Charles 注册码，便于确定性测试。
// name 为用户名；suffix 为随机后缀（生成时取 100-9999）。
// 返回 18 位小写十六进制字符串：前 2 位为待解密块的字节异或，后 16 位为 RC5 解密结果。
func charlesKey(name string, suffix int) string {
	prefix := uint64(charlesCalcPrefix(name)^charlesNamePrefix) << 32
	// 源算法按 suffix>>16 分支拼装低 32 位；生成的后缀在 [100,10000) 内该分支恒走默认值，
	// 因此这里直接按默认分支固定高字节为 0x01、低 24 位放后缀。
	prefix |= uint64(0x01000000 | (suffix & 0xffffff))
	out := newCharlesRC5(charlesRC5KeyKey).decrypt(prefix)
	return fmt.Sprintf("%02x%016x", charlesXor(prefix), out)
}

// CharlesKey 用随机后缀为指定用户名生成 Charles 注册码。
// name 为用户名；随机后缀取自 [100, 9999]。
// 返回 18 位小写十六进制字符串，随机数读取失败时返回错误。
func CharlesKey(name string) (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(9900))
	if err != nil {
		return "", fmt.Errorf("generate random suffix: %w", err)
	}
	return charlesKey(name, int(n.Int64())+100), nil
}
