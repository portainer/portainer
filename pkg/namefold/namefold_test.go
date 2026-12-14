package namefold

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestEqual(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want bool
	}{
		{name: "identical", a: "kate", b: "kate", want: true},
		{name: "ASCII case differs", a: "Kate@Example.COM", b: "kate@example.com", want: true},
		{name: "different names", a: "kate", b: "kat", want: false},
		{name: "accented letter case differs", a: "\u00C9ric", b: "\u00E9ric", want: true},
		{name: "a-ring case differs", a: "\u00C5sa", b: "\u00E5sa", want: true},
		{name: "cyrillic case differs", a: "\u0418\u0432\u0430\u043D", b: "\u0438\u0432\u0430\u043D", want: true},
		{name: "decomposed accent case differs", a: "E\u0301ric", b: "e\u0301ric", want: true},
		{name: "kelvin sign is not k", a: "\u212Aate", b: "kate", want: false},
		{name: "kelvin sign is not K", a: "\u212Aate", b: "Kate", want: false},
		{name: "long s is not s", a: "\u017Fecure", b: "secure", want: false},
		{name: "angstrom sign is not a-ring", a: "\u212Bsa", b: "\u00E5sa", want: false},
		{name: "micro sign is not mu", a: "\u00B5", b: "\u03BC", want: false},
		{name: "rounded ve is not ve", a: "\u1C80\u0430", b: "\u0432\u0430", want: false},
		{name: "final sigma is not sigma", a: "\u03C2", b: "\u03C3", want: false},
		{name: "ypogegrammeni is not iota", a: "\u0345", b: "\u03B9", want: false},
		{name: "dotted capital I is not i", a: "\u0130van", b: "ivan", want: false},
		{name: "greek case differs", a: "\u03A3\u03BF\u03C6\u03AF\u03B1", b: "\u03C3\u03BF\u03C6\u03AF\u03B1", want: true},
		{name: "compatibility character matches itself", a: "\u212Aate", b: "\u212Aate", want: true},
		{name: "different invalid bytes", a: "a\xffb", b: "a\xfeb", want: false},
		{name: "same invalid bytes", a: "a\xffb", b: "a\xffb", want: true},
		{name: "prefix", a: "kate", b: "kates", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, Equal(tt.a, tt.b))
			assert.Equal(t, tt.want, Equal(tt.b, tt.a))
		})
	}
}

func TestToLower(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "ASCII letters", in: "Kate@Example.COM", want: "kate@example.com"},
		{name: "accented letters", in: "\u00C9ric \u00C5sa", want: "\u00E9ric \u00E5sa"},
		{name: "kelvin sign stays", in: "\u212Aate", want: "\u212Aate"},
		{name: "angstrom sign stays", in: "\u212Bsa", want: "\u212Bsa"},
		{name: "dotted capital I stays", in: "\u0130van", want: "\u0130van"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, ToLower(tt.in))
		})
	}
}
