package registry

// localeCompare is String.prototype.localeCompare with the 'en' locale,
// which npm uses (@isaacs/string-locale-compare) to order dependency maps,
// the paths of its tree and its lockfile: ICU's root collation. Package
// names (URL-safe ASCII) and the paths made of them are ASCII, whose
// collation is reproduced here: whitespace, then punctuation and symbols in
// ICU's order, then digits, then letters with case ignored; equal strings
// so far are ordered by case, lowercase first, and other control
// characters are ignorable. Code points beyond ASCII are ordered after
// ASCII by code point, which ICU does not do, and strings ICU finds equal
// are ordered by their bytes, so that the order is total.
func localeCompare(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	// Primary level.
	i, j := 0, 0
	for {
		for i < len(ra) && primaryWeight(ra[i]) == 0 {
			i++
		}
		for j < len(rb) && primaryWeight(rb[j]) == 0 {
			j++
		}
		if i == len(ra) || j == len(rb) {
			if i < len(ra) {
				return 1
			}
			if j < len(rb) {
				return -1
			}
			break
		}
		if wa, wb := primaryWeight(ra[i]), primaryWeight(rb[j]); wa != wb {
			if wa < wb {
				return -1
			}
			return 1
		}
		i++
		j++
	}
	// Tertiary level: case, lowercase first.
	i, j = 0, 0
	for {
		for i < len(ra) && primaryWeight(ra[i]) == 0 {
			i++
		}
		for j < len(rb) && primaryWeight(rb[j]) == 0 {
			j++
		}
		if i == len(ra) || j == len(rb) {
			break
		}
		ua, ub := ra[i] >= 'A' && ra[i] <= 'Z', rb[j] >= 'A' && rb[j] <= 'Z'
		if ua != ub {
			if ub {
				return -1
			}
			return 1
		}
		i++
		j++
	}
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// asciiCollationOrder lists printable ASCII in ICU's root collation order
// (letters case-folded): what Node prints for the 95 characters sorted
// with localeCompare(…, 'en').
const asciiCollationOrder = " _-,;:!?.'\"()[]{}@*/\\&#%`^+<=>|~$0123456789abcdefghijklmnopqrstuvwxyz"

var asciiPrimary = func() [128]int {
	var w [128]int
	// Tab, line feed, vertical tab, form feed and carriage return come
	// before the space.
	for k, c := range "\t\n\v\f\r" {
		w[c] = 1 + k
	}
	for k, c := range asciiCollationOrder {
		w[c] = 10 + k
		if c >= 'a' && c <= 'z' {
			w[c-'a'+'A'] = 10 + k
		}
	}
	return w
}()

// primaryWeight is a code point's primary collation weight; 0 is
// ignorable.
func primaryWeight(r rune) int {
	if r < 128 {
		return asciiPrimary[r]
	}
	return 1000 + int(r)
}
