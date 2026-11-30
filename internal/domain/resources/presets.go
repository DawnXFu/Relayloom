package resources

import "slices"

const AuditedPresetLicense = "Relayloom-Builtin"

// BuiltinPresetPack is one audited default rule pack. IDs and names are shared
// with the desktop frontend so both sides can recognize the same defaults.
type BuiltinPresetPack struct {
	ID    string     `json:"id"`
	Name  string     `json:"name"`
	Atoms []RuleAtom `json:"atoms"`
}

var builtinPresetPacks = []BuiltinPresetPack{
	{
		ID:   "lan",
		Name: "局域网与私有地址（LAN）",
		Atoms: []RuleAtom{
			{Kind: "suffix", Value: "local"},
			{Kind: "suffix", Value: "localhost"},
			{Kind: "cidr", Value: "10.0.0.0/8"},
			{Kind: "cidr", Value: "100.64.0.0/10"},
			{Kind: "cidr", Value: "127.0.0.0/8"},
			{Kind: "cidr", Value: "169.254.0.0/16"},
			{Kind: "cidr", Value: "172.16.0.0/12"},
			{Kind: "cidr", Value: "192.168.0.0/16"},
			{Kind: "cidr", Value: "::1/128"},
			{Kind: "cidr", Value: "fc00::/7"},
			{Kind: "cidr", Value: "fe80::/10"},
		},
	},
	{
		ID:   "cn_domains",
		Name: "常用国内直连域名（基础）",
		Atoms: []RuleAtom{
			{Kind: "suffix", Value: "cn"},
			{Kind: "suffix", Value: "baidu.com"},
			{Kind: "suffix", Value: "qq.com"},
			{Kind: "suffix", Value: "wechat.com"},
			{Kind: "suffix", Value: "weixin.qq.com"},
			{Kind: "suffix", Value: "taobao.com"},
			{Kind: "suffix", Value: "tmall.com"},
			{Kind: "suffix", Value: "jd.com"},
			{Kind: "suffix", Value: "bilibili.com"},
			{Kind: "suffix", Value: "zhihu.com"},
			{Kind: "suffix", Value: "163.com"},
			{Kind: "suffix", Value: "126.com"},
			{Kind: "suffix", Value: "alipay.com"},
			{Kind: "suffix", Value: "meituan.com"},
			{Kind: "suffix", Value: "douyin.com"},
			{Kind: "suffix", Value: "bytedance.com"},
			{Kind: "suffix", Value: "xiaomi.com"},
			{Kind: "suffix", Value: "mi.com"},
			{Kind: "suffix", Value: "huawei.com"},
			{Kind: "suffix", Value: "12306.cn"},
		},
	},
	{
		ID:   "ai_services",
		Name: "常用 AI 服务域名",
		Atoms: []RuleAtom{
			{Kind: "suffix", Value: "openai.com"},
			{Kind: "suffix", Value: "chatgpt.com"},
			{Kind: "suffix", Value: "oaistatic.com"},
			{Kind: "suffix", Value: "oaiusercontent.com"},
			{Kind: "suffix", Value: "anthropic.com"},
			{Kind: "suffix", Value: "claude.ai"},
			{Kind: "suffix", Value: "gemini.google.com"},
			{Kind: "suffix", Value: "generativelanguage.googleapis.com"},
			{Kind: "suffix", Value: "aistudio.google.com"},
			{Kind: "suffix", Value: "perplexity.ai"},
			{Kind: "suffix", Value: "cursor.sh"},
			{Kind: "suffix", Value: "cursor.com"},
			{Kind: "suffix", Value: "poe.com"},
		},
	},
	{
		ID:   "overseas_dev",
		Name: "常用海外与开发平台",
		Atoms: []RuleAtom{
			{Kind: "suffix", Value: "google.com"},
			{Kind: "suffix", Value: "googleapis.com"},
			{Kind: "suffix", Value: "gstatic.com"},
			{Kind: "suffix", Value: "youtube.com"},
			{Kind: "suffix", Value: "googlevideo.com"},
			{Kind: "suffix", Value: "ytimg.com"},
			{Kind: "suffix", Value: "github.com"},
			{Kind: "suffix", Value: "githubusercontent.com"},
			{Kind: "suffix", Value: "githubassets.com"},
			{Kind: "suffix", Value: "telegram.org"},
			{Kind: "suffix", Value: "t.me"},
			{Kind: "suffix", Value: "x.com"},
			{Kind: "suffix", Value: "twitter.com"},
			{Kind: "suffix", Value: "wikipedia.org"},
			{Kind: "suffix", Value: "docker.com"},
			{Kind: "suffix", Value: "npmjs.org"},
			{Kind: "suffix", Value: "cloudflare.com"},
		},
	},
	{
		ID:   "ads_basic",
		Name: "常见广告与追踪（基础）",
		Atoms: []RuleAtom{
			{Kind: "suffix", Value: "doubleclick.net"},
			{Kind: "suffix", Value: "googlesyndication.com"},
			{Kind: "suffix", Value: "googleadservices.com"},
			{Kind: "suffix", Value: "adservice.google.com"},
			{Kind: "suffix", Value: "ads.twitter.com"},
			{Kind: "suffix", Value: "analytics.tiktok.com"},
		},
	},
}

// BuiltinPresetPacks returns a copy of the audited default packs so callers
// cannot mutate the shared definitions.
func BuiltinPresetPacks() []BuiltinPresetPack {
	result := make([]BuiltinPresetPack, len(builtinPresetPacks))
	for i, pack := range builtinPresetPacks {
		result[i] = BuiltinPresetPack{ID: pack.ID, Name: pack.Name, Atoms: slices.Clone(pack.Atoms)}
	}
	return result
}

// IsAuditedPresetAtoms reports whether atoms exactly match one of the
// built-in audited preset rule packs.
func IsAuditedPresetAtoms(atoms []RuleAtom) bool {
	if len(atoms) == 0 {
		return false
	}
	for _, pack := range builtinPresetPacks {
		if slices.Equal(atoms, pack.Atoms) {
			return true
		}
	}
	return false
}
