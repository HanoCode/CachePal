package services

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// 规则商店清单签名。
//
// 为什么需要：sha256 只能防下载出错，防不了清单本身被篡改——攻击者改了
// registry.json 里的 packs[].sha256，客户端就会装下被替换的包。签名把
// 「清单内容 → 官方私钥」绑定起来：私钥只在发布机器上，公钥编译进客户端。
//
// 断言内容是「去掉 signature 字段后的清单 JSON，按 Go 结构体重新编码」。
// 因此签名与空白、字段顺序无关，发布工具（scripts/rulepack sign）与客户端
// 必须用同一份结构体编码，这一点由 docs/rule-store-api.md 写死。
//
// 阶段策略：客户端编译时带公钥（ruleStorePublicKey）即强制验签；未带公钥的
// 构建（例如社区自行编译）只在清单带签名时校验，不带签名则照常使用。
//
// 分阶段上线：
//  1. 先让签名成为可选字段（当前状态：所有客户端都接受无签名清单）；
//  2. 官方清单开始签名后，再用 scripts/rulepack keygen 生成**干净环境**下的
//     密钥与各平台预编译二进制（init() 中钉住公钥）——一旦钉住就不能再换，
//     任何私钥轮换都需要客户端发版。

// ruleStoreDevMode 由构建参数注入：-X github.com/HanoCode/CachePal/internal/services.ruleStoreDevMode=1
// 仅用于本地端到端测试，允许清单与包走非回环的 http 地址。默认空。
var ruleStoreDevMode = ""

// defaultRuleStorePublicKey 是官方清单签名公钥（base64 的 32 字节 Ed25519）。
// 由 scripts/rulepack keygen --pin 写入这里。路径必须是普通变量：`go test`
// 会用链接器覆盖 -X 指定的变量，const 不行。
var defaultRuleStorePublicKey = ""

// ruleStorePublicKey 返回应当使用的公钥：可用 -X 覆盖（测试与自建源发布用），
// 否则退回钉住的默认值。
func ruleStorePublicKey() string {
	if overrideRuleStorePublicKey != "" {
		return overrideRuleStorePublicKey
	}
	return defaultRuleStorePublicKey
}

// overrideRuleStorePublicKey 由 -X 注入，用于端到端测试替换公钥。
var overrideRuleStorePublicKey = ""

// catalogSigner 抽象验签实现，测试可注入。
type catalogSigner interface {
	// Verify 校验断言内容与签名；签名为 nil 时由实现决定是否必须存在。
	Verify(assertion []byte, sig *RuleCatalogSignature) error
	// Enforced 表示当前构建是否强制要求签名存在。
	Enforced() bool
}

// ed25519Signer 基于编译进二进制的公钥验签。
type ed25519Signer struct {
	pub      ed25519.PublicKey
	enforced bool
}

// signingKeyFingerprint 返回公钥指纹：sha256(公钥) 的前 16 位十六进制。
// 清单里写指纹而不是整段公钥，既便于日志比对，也避免公钥替换后仍「看起来一样」。
func signingKeyFingerprint(pub []byte) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:])[:16]
}

func (e ed25519Signer) Enforced() bool { return e.enforced }

func (e ed25519Signer) Verify(assertion []byte, sig *RuleCatalogSignature) error {
	// 未钉住公钥的构建（社区自编译）：无从校验，只在清单带签名时做一次
	// 格式检查，不拒绝。
	if e.pub == nil {
		if sig != nil && (len(strings.TrimSpace(sig.Sig)) == 0 || !strings.EqualFold(strings.TrimSpace(sig.Alg), "ed25519")) {
			return errors.New("清单签名格式无效")
		}
		return nil
	}
	if sig == nil {
		// 没有签名的清单只在强制验签的构建上才算失败，未强制时视为普通的
		// 自建源清单。
		if e.enforced {
			return errors.New("清单缺少签名，已拒绝使用")
		}
		return nil
	}
	if !strings.EqualFold(strings.TrimSpace(sig.Alg), "ed25519") {
		return fmt.Errorf("不支持的清单签名算法: %q", sig.Alg)
	}
	if want := signingKeyFingerprint(e.pub); sig.Key != "" && !strings.EqualFold(sig.Key, want) {
		return fmt.Errorf("清单签名公钥指纹不匹配（期望 %s）", want)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sig.Sig))
	if err != nil || len(raw) != ed25519.SignatureSize {
		return errors.New("清单签名格式无效")
	}
	if !ed25519.Verify(e.pub, assertion, raw) {
		return errors.New("清单签名校验失败，已拒绝使用（可能被篡改）")
	}
	return nil
}

// catalogSigningAssertion 返回清单的断言内容：复制一份并清空 signature，
// 按同一结构体重新编码。任何一次编码结果都必须稳定，否则签名无法复现。
func catalogSigningAssertion(b []byte) ([]byte, error) {
	var cat RuleCatalog
	if err := json.Unmarshal(b, &cat); err != nil {
		return nil, fmt.Errorf("解析清单失败: %w", err)
	}
	cat.Signature = nil
	return json.Marshal(cat)
}

// verifyCatalogSignature 校验清单签名。signer 为 nil 时使用内置公钥。
func verifyCatalogSignature(b []byte, signer catalogSigner) error {
	if signer == nil {
		signer = defaultCatalogSigner()
	}
	if _, err := parseRuleCatalog(b); err != nil {
		return err
	}
	var probe struct {
		Signature *RuleCatalogSignature `json:"signature"`
	}
	_ = json.Unmarshal(b, &probe)
	if probe.Signature == nil && !signer.Enforced() {
		return nil
	}
	assertion, err := catalogSigningAssertion(b)
	if err != nil {
		return err
	}
	return signer.Verify(assertion, probe.Signature)
}

// catalogSignatureEnforced 报告当前构建是否强制验签（供界面展示信任等级）。
func catalogSignatureEnforced() bool { return defaultCatalogSigner().Enforced() }

// defaultCatalogSigner 按当前公钥构造验签器。不缓存：测试会覆盖公钥变量。
func defaultCatalogSigner() catalogSigner {
	pub := strings.TrimSpace(ruleStorePublicKey())
	if pub == "" {
		return ed25519Signer{enforced: false}
	}
	raw, err := base64.StdEncoding.DecodeString(pub)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		// 公钥配置错误时按未强制处理，避免整条商店因一个配置失误而不可用；
		// 发布检查清单要求对配置好的构建执行一次验签测试。
		return ed25519Signer{enforced: false}
	}
	return ed25519Signer{pub: ed25519.PublicKey(raw), enforced: true}
}

// 以下三个导出函数只给 scripts/test-rule-store.sh 的临时测试程序使用，
// 让端到端脚本能直接调用生产实现验签，而不必复制一份算法。

// SetRuleStorePublicKeyForTest 覆盖钉住的公钥（脚本用，勿在业务代码调用）。
func SetRuleStorePublicKeyForTest(pub string) { overrideRuleStorePublicKey = pub }

// VerifyCatalogSignatureForTest 对一份清单字节执行生产验签逻辑。
func VerifyCatalogSignatureForTest(b []byte) error { return verifyCatalogSignature(b, nil) }
