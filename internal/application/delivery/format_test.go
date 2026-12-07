package delivery

import (
	"testing"
)

func TestFormatForMapsOnlyDeliverableTargetFormats(t *testing.T) {
	cases := map[string]struct {
		extension string
		media     string
	}{
		"uri_base64": {".txt", "text/plain; charset=utf-8"},
		"mihomo":     {".yaml", "application/yaml; charset=utf-8"},
		"singbox":    {".json", "application/json; charset=utf-8"},
	}
	for format, want := range cases {
		got, ok := FormatFor(format)
		if !ok {
			t.Errorf("%s is a published format but was not deliverable", format)
			continue
		}
		if got.Format != format || got.Extension != want.extension || got.Media != want.media {
			t.Errorf("%s = %+v, want extension %q media %q", format, got, want.extension, want.media)
		}
	}
	if _, ok := FormatFor("unknown"); ok {
		t.Error("an unknown format must not claim a delivery name")
	}
}

func TestFormatFilenameKeepsUserTextAndReplacesWhatAFileNameCannotCarry(t *testing.T) {
	cases := map[string]string{
		"Config A":              "Config A.yaml",
		"  节点 订阅  ":             "节点 订阅.yaml",
		`a/b\c:d*e?f"g<h>i|j;k`: "a_b_c_d_e_f_g_h_i_j_k.yaml",
		"line\nbreak\tname":     "linebreakname.yaml",
		" .trailing dots. ":     "trailing dots.yaml",
		"":                      "Relayloom.yaml",
		"..":                    "Relayloom.yaml",
		"配置文件 with spaces.txt":  "配置文件 with spaces.txt.yaml",
	}
	format, ok := FormatFor("mihomo")
	if !ok {
		t.Fatal("mihomo must be deliverable")
	}
	for name, want := range cases {
		if got := format.Filename(name); got != want {
			t.Errorf("Filename(%q) = %q, want %q", name, got, want)
		}
	}
}
