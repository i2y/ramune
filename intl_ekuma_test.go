//go:build !jsc && !nointl

package ramune_test

import (
	"encoding/json"
	"testing"
)

// TestIntlEkuma checks Intl on Ekuma, whose intl package intl_ekuma.go
// links: the results are those of Node v26.14.0 with its full ICU.
func TestIntlEkuma(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()
	got := mustEvalString(t, r, `(() => {
  const d = new Date(Date.UTC(2026, 11, 9, 15, 4, 5));
  return JSON.stringify([
    typeof Intl,
    new Intl.DateTimeFormat('en-US', { timeZone: 'America/New_York', dateStyle: 'full', timeStyle: 'long' }).format(d),
    new Intl.DateTimeFormat('ja-JP', { timeZone: 'Asia/Tokyo', dateStyle: 'full', timeStyle: 'long' }).format(d),
    new Intl.DateTimeFormat('en-US', { timeZone: 'UTC', hour: 'numeric', minute: 'numeric', hour12: false }).formatToParts(d).map(p => p.type + ':' + p.value).join('|'),
    new Intl.NumberFormat('de-DE', { style: 'currency', currency: 'EUR' }).format(1234567.891),
    new Intl.NumberFormat('en-IN').format(1234567.891),
    (1234567.891).toLocaleString('fr-FR'),
    ['ä', 'a', 'z'].sort(new Intl.Collator('de').compare).join(','),
    ['ä', 'a', 'z'].sort(new Intl.Collator('sv').compare).join(','),
    new Intl.PluralRules('en-US').select(1) + ',' + new Intl.PluralRules('ar').select(3),
    new Intl.RelativeTimeFormat('en', { numeric: 'auto' }).format(-1, 'day'),
    new Intl.ListFormat('en', { type: 'conjunction' }).format(['a', 'b', 'c']),
    new Intl.Segmenter('ja', { granularity: 'word' }).segment('今日は良い天気').containing(0).segment,
    Intl.supportedValuesOf('timeZone').length > 300,
    d.toLocaleDateString('en-US', { timeZone: 'UTC' }),
    'Straße'.localeCompare('Strasse', 'de'),
  ]);
})()`)
	want := []any{
		"object",
		"Wednesday, December 9, 2026 at 10:04:05 AM EST",
		"2026年12月10日木曜日 0:04:05 JST",
		"hour:15|literal::|minute:04",
		"1.234.567,89\u00a0€",
		"12,34,567.891",
		"1\u202f234\u202f567,891",
		"a,ä,z",
		"a,z,ä",
		"one,few",
		"yesterday",
		"a, b, and c",
		"今日",
		true,
		"12/9/2026",
		1,
	}
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	// json.Marshal escapes no character these strings hold, so equal
	// values give equal text.
	if got != string(wantJSON) {
		t.Errorf("got  %s\nwant %s", got, wantJSON)
	}
}
