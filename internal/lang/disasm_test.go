package lang_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

func TestTokenizeDisasm(t *testing.T) {
	t.Parallel()
	const (
		mnemonic  = lang.TokenMnemonic
		register  = lang.TokenRegister
		directive = lang.TokenDirective
		label     = lang.TokenLabel
		number    = lang.TokenNumber
	)
	for _, tc := range []struct {
		text string
		want []expectedToken
	}{
		{"", nil},
		{"(bad)", nil},
		{"call   a3f0 <main>", []expectedToken{{"call", mnemonic}, {"a3f0", number}, {"<main>", label}}},
		{"mov    rsi,QWORD PTR fs:0x28", []expectedToken{
			{"mov", mnemonic}, {"rsi", register}, {"QWORD", directive}, {"PTR", directive}, {"fs", register}, {"0x28", number},
		}},
		{"je     3016 <error@@Base-0x254>", []expectedToken{{"je", mnemonic}, {"3016", number}, {"<error@@Base-0x254>", label}}},
		{"call   3020 <operator#x>", []expectedToken{{"call", mnemonic}, {"3020", number}, {"<operator#x>", label}}},
		{"jmp    3020 <größe", []expectedToken{{"jmp", mnemonic}, {"3020", number}, {"<größe", label}}}, // cut short
		{"mov    edi,0x0 <a> <b>", []expectedToken{{"mov", mnemonic}, {"edi", register}, {"0x0", number}, {"<a> <b>", label}}},
		{"data16 cs nop WORD PTR [rax]", []expectedToken{
			{"data16", mnemonic}, {"cs", mnemonic}, {"nop", mnemonic}, {"WORD", directive}, {"PTR", directive}, {"rax", register},
		}},
		{"vfrobnicate xmm0,XMMWORD PTR [rsi]", []expectedToken{
			{"vfrobnicate", mnemonic}, {"xmm0", register}, {"XMMWORD", directive}, {"PTR", directive}, {"rsi", register},
		}},
		{"lea    rdi,[rip+0x2f]        # 0x404010 <stdout>", []expectedToken{
			{"lea", mnemonic}, {"rdi", register}, {"rip", register}, {"0x2f", number}, {"# 0x404010", lang.TokenComment}, {"<stdout>", label},
		}},
		{"movq   $0x8,%fs:-0x8(%rbp)", []expectedToken{
			{"movq", mnemonic}, {"$0x8", number}, {"%fs", register}, {"0x8", number}, {"%rbp", register},
		}},
		{"syscall", []expectedToken{{"syscall", lang.TokenUnusualMnemonic}}},
	} {
		t.Run(tc.text, func(t *testing.T) {
			t.Parallel()
			var got []expectedToken
			runes, end := []rune(tc.text), 0
			for _, tok := range lang.TokenizeDisasm(tc.text) {
				assert.GreaterOrEqual(t, tok.Start, end, "tokens overlap")
				end = tok.End
				got = append(got, expectedToken{string(runes[tok.Start:tok.End]), tok.Kind})
			}
			assert.Equal(t, tc.want, got)
		})
	}
}
