package delivery

import "testing"

func TestIsConcreteExternalIPv4DelegatesToDomain(t *testing.T) {
	if !IsConcreteExternalIPv4("10.66.66.4") {
		t.Fatal("expected 10.66.66.4 to be valid")
	}
	for _, bad := range []string{"", "0.0.0.0", "127.0.0.1", "198.18.0.1", "255.255.255.255"} {
		if IsConcreteExternalIPv4(bad) {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}
}

func TestURLForHostUsesConcreteHostOrLoopbackFallback(t *testing.T) {
	token := make([]byte, 32)
	token[0] = 7
	if got, want := URLForHost("10.66.66.4", 27891, token), "http://10.66.66.4:27891"+Path(token); got != want {
		t.Fatalf("URLForHost(concrete) = %q, want %q", got, want)
	}
	if got, want := URLForHost("", 27891, token), URL(27891, token); got != want {
		t.Fatalf("URLForHost(empty) = %q, want %q", got, want)
	}
	if got, want := URLForHost("0.0.0.0", 27891, token), URL(27891, token); got != want {
		t.Fatalf("URLForHost(wildcard) = %q, want %q", got, want)
	}
}
