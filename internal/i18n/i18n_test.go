package i18n

import "testing"

func TestDictionariesSymmetricAndNonEmpty(t *testing.T) {
	if len(zhDict) == 0 {
		t.Fatal("zhDict must not be empty")
	}
	for k, v := range zhDict {
		if v == "" {
			t.Errorf("zhDict[%q] is empty", k)
		}
		enVal, ok := enDict[k]
		if !ok || enVal == "" {
			t.Errorf("key %q present in zhDict but missing/empty in enDict", k)
		}
	}
	for k, v := range enDict {
		if v == "" {
			t.Errorf("enDict[%q] is empty", k)
		}
		if _, ok := zhDict[k]; !ok {
			t.Errorf("key %q present in enDict but missing in zhDict", k)
		}
	}
}

func TestTranslationLookupAndFallback(t *testing.T) {
	if got := T(LangZH, "app.title"); got != "握手 SynAck" {
		t.Errorf("T(zh, app.title) = %q, want 握手 SynAck", got)
	}
	if got := T(LangEN, "app.title"); got != "SynAck" {
		t.Errorf("T(en, app.title) = %q, want SynAck", got)
	}
	if got := T(LangEN, "nonexistent.key"); got != "nonexistent.key" {
		t.Errorf("T(en, missing) = %q, want key fallback", got)
	}
}
