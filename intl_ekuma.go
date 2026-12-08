//go:build !jsc && !nointl

package ramune

// Ekuma's intl package gives every VM Intl (ECMA-402, with data for every
// CLDR locale) and Temporal its non-ISO calendars, as Node has with its full
// ICU. It adds about 9 MB to a binary, and its data come with notices that a
// distribution must include (scripts/ekuma-notices.sh prints them);
// -tags nointl leaves it out.
import _ "github.com/hajimehoshi/ekuma/intl"
