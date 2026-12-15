// Ported from maennchen/zipstream-php 3.2.2 (MIT) and stechstudio/laravel-zipstream 5.15.0 (MIT).

package zipstream

import "time"

// DateTimeToDOSTime packs wall-clock fields in the timestamp's location, like
// ZipStream\Time::dateTimeToDosTime. For example, midnight on 1980-01-01 is 0x00210000.
func DateTimeToDOSTime(t time.Time) (uint32, error) {
	year, month, day := t.Date()
	if t.Unix() < 315532800 || year < 1980 || year > 2107 {
		return 0, failure("encode DOS time", ErrDOSTimeOverflow, "", nil)
	}
	hour, minute, second := t.Clock()
	return uint32(year-1980)<<25 | uint32(month)<<21 | uint32(day)<<16 |
		uint32(hour)<<11 | uint32(minute)<<5 | uint32(second>>1), nil
}
