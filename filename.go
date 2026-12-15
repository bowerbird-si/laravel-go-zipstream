// Ported from maennchen/zipstream-php 3.2.2 (MIT) and stechstudio/laravel-zipstream 5.15.0 (MIT).

package zipstream

import "strings"

var windowsCharacters = strings.NewReplacer(
	"\\", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_",
)

// FilterFilename applies ZipStream\File::filterFilename with traversal and control-byte checks.
// For example, "/docs/a:b.txt" becomes "docs/a_b.txt".
func FilterFilename(name string) (string, error) {
	name = strings.TrimLeft(name, "/")
	if !safeZipPath(name) || len(name) > max16 {
		return "", failure("filter filename", ErrInvalidFileName, "", nil)
	}
	filtered := windowsCharacters.Replace(name)
	if !safeZipPath(filtered) || len(filtered) > max16 {
		return "", failure("filter filename", ErrInvalidFileName, "", nil)
	}
	return filtered, nil
}

func asciiLetter(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z'
}

func hasControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func safeZipPath(name string) bool {
	if name == "" || hasControl(name) || len(name) >= 2 && asciiLetter(name[0]) && name[1] == ':' {
		return false
	}
	for i := 0; i <= len(name); {
		end := strings.IndexAny(name[i:], "/\\")
		if end < 0 {
			end = len(name) - i
		}
		part := name[i : i+end]
		if part == "." || part == ".." || hasUnsafeSegmentName(part) {
			return false
		}
		i += end + 1
	}
	return true
}

func hasUnsafeSegmentName(part string) bool {
	if part == "" {
		return false
	}
	last := part[len(part)-1]
	if last == '.' || last == ' ' {
		return true
	}
	stem, _, _ := strings.Cut(part, ".")
	stem = strings.TrimRight(stem, " ")
	return isWindowsDeviceName(stem)
}

func isWindowsDeviceName(stem string) bool {
	upper := strings.ToUpper(stem)
	switch upper {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"COM\u00b9", "COM\u00b2", "COM\u00b3",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
		"LPT\u00b9", "LPT\u00b2", "LPT\u00b3":
		return true
	default:
		return false
	}
}

// NormalizeZipPath applies STS\ZipStream\Models\File::getZipPath with safe ZIP filename rules.
// For example, NormalizeZipPath("/docs//café.txt", true) returns "docs/cafe.txt".
func NormalizeZipPath(path string, ascii bool) (string, error) {
	path = strings.TrimLeft(path, "/")
	if !safeZipPath(path) {
		return "", failure("normalize ZIP path", ErrInvalidFileName, "", nil)
	}

	var out strings.Builder
	for segment := range strings.SplitSeq(path, "/") {
		if segment == "" {
			continue
		}
		if ascii {
			for part := range strings.SplitSeq(segment, "\\") {
				if part != "" && ToASCII(part) == "" {
					return "", failure("normalize ZIP path", ErrInvalidFileName, "empty transliterated segment", nil)
				}
			}
			segment = ToASCII(segment)
		}
		if out.Len() != 0 {
			out.WriteByte('/')
		}
		out.WriteString(segment)
	}
	if strings.HasSuffix(path, "/") {
		out.WriteByte('/')
	}
	return FilterFilename(out.String())
}

// ToASCII transliterates common characters as in Laravel's Str::ascii.
// For example, ToASCII("Crème brûlée") returns "Creme brulee".
func ToASCII(s string) string {
	var out strings.Builder
	for _, r := range s {
		if r < 128 {
			out.WriteByte(byte(r))
		} else {
			out.WriteString(asciiRunes[r])
		}
	}
	return out.String()
}

// EnsureZipExtension applies Laravel's Str::finish with ".zip".
// For example, EnsureZipExtension("report") returns "report.zip".
func EnsureZipExtension(name string) string {
	if name == "" {
		return "download.zip"
	}
	for strings.HasSuffix(name, ".zip") {
		name = strings.TrimSuffix(name, ".zip")
	}
	return name + ".zip"
}

var asciiRunes = func() map[rune]string {
	mapping := make(map[rune]string)
	for ascii, runes := range asciiGroups {
		for _, r := range runes {
			mapping[r] = ascii
		}
	}
	return mapping
}()

var asciiGroups = map[string]string{
	" ":    "              　",
	"\"":   "“”„‟″",
	"'":    "‘’‚‛′",
	"-":    "‐‑‒–—―−",
	".":    "․",
	"..":   "‥",
	"...":  "…",
	"A":    "ÀÁÂÃÄÅĀĂĄǍǞǠǺȀȂȦȺƏАΑΆ",
	"AE":   "ÆǢǼ",
	"B":    "ƁƂɃБΒ",
	"C":    "ÇĆĈĊČƇȻЧ",
	"Ch":   "Χ",
	"D":    "ĎÐĐƉƊƋДΔ",
	"DZ":   "ǄǱ",
	"Dz":   "ǅǲ",
	"E":    "ÈÉÊËĒĔĖĘĚȄȆȨƐƎɆЕЁЭΕΈ",
	"F":    "ƑФΦ",
	"G":    "ĜĞĠĢǦǴƓǤГҐΓ",
	"H":    "ĤȞĦȞХ",
	"I":    "ÌÍÎÏĨĪĬĮİǏȈȊƗИЙІΗΙΉΊΪ",
	"IJ":   "Ĳ",
	"J":    "ĴɈ",
	"K":    "ĶǨƘКΚ",
	"L":    "ĹĻĽŁȽЛΛ",
	"LJ":   "Ǉ",
	"Lj":   "ǈ",
	"M":    "МΜ",
	"N":    "ÑŃŅŇǸŊƝȠНΝ",
	"NJ":   "Ǌ",
	"Nj":   "ǋ",
	"O":    "ÒÓÔÕÖŌŎŐƠǑǪǬȌȎȪȬȮȰØƆƟОΟΩΌΏ",
	"OE":   "Œ",
	"P":    "ƤПΠ",
	"Ps":   "Ψ",
	"R":    "ŔŖŘȐȒɌРΡ",
	"S":    "ŚŜŞŠȘƩСΣ",
	"SS":   "ẞ",
	"Sh":   "Ш",
	"Shch": "Щ",
	"T":    "ŢŤȚŦƬƮȾТΤ",
	"TH":   "Þ",
	"Th":   "Θ",
	"Ts":   "Ц",
	"U":    "ÙÚÛÜŨŪŬŮŰŲƯǓǕǗǙǛȔȖɄУ",
	"V":    "ƲВ",
	"W":    "Ŵ",
	"X":    "Ξ",
	"Y":    "ÝŶŸȲƳɎЫΥΎΫ",
	"Ya":   "Я",
	"Ye":   "Є",
	"Yi":   "Ї",
	"Yu":   "Ю",
	"Z":    "ŹŻŽƵȤЗΖ",
	"Zh":   "Ж",
	"a":    "àáâãäåāăąǎǟǡǻȁȃȧⱥəаαά",
	"ae":   "æǣǽ",
	"b":    "ɓƃƀбβ",
	"c":    "çćĉċčƈȼч",
	"ch":   "χ",
	"d":    "ďðđɖɗƌдδ",
	"dz":   "ǆǳ",
	"e":    "èéêëēĕėęěȅȇȩɛǝɇеёэεέ",
	"f":    "ƒфφ",
	"g":    "ĝğġģǧǵɠǥгґγ",
	"h":    "ĥȟħȟх",
	"i":    "ìíîïĩīĭįǐȉȋıɨийіηιήίϊΐ",
	"ij":   "ĳ",
	"j":    "ĵǰɉ",
	"k":    "ķǩƙĸкκ",
	"l":    "ĺļľłƚлλ",
	"lj":   "ǉ",
	"m":    "мμ",
	"n":    "ñńņňǹŋɲƞнν",
	"nj":   "ǌ",
	"o":    "òóôõöōŏőơǒǫǭȍȏȫȭȯȱøɔɵоοωόώ",
	"oe":   "œ",
	"p":    "ƥпπ",
	"ps":   "ψ",
	"r":    "ŕŗřȑȓɍрρ",
	"s":    "śŝşšſșʃсσς",
	"sh":   "ш",
	"shch": "щ",
	"ss":   "ß",
	"t":    "ţťțŧƭʈⱦтτ",
	"th":   "þθ",
	"ts":   "ц",
	"u":    "ùúûüũūŭůűųưǔǖǘǚǜȕȗʉу",
	"v":    "ʋв",
	"w":    "ŵ",
	"x":    "ξ",
	"y":    "ýÿŷȳƴɏыυύϋΰ",
	"ya":   "я",
	"ye":   "є",
	"yi":   "ї",
	"yu":   "ю",
	"z":    "źżžƶȥзζ",
	"zh":   "ж",
}
