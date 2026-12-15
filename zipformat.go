// Ported from maennchen/zipstream-php 3.2.2 (MIT) and stechstudio/laravel-zipstream 5.15.0 (MIT).

package zipstream

import (
	"bytes"
	"encoding/binary"
	"math"
)

const (
	max16             = math.MaxUint16
	max32             = math.MaxUint32
	centralHeaderSize = 46
	localHeaderSize   = 30
)

var eocdSignatureBytes = []byte("PK\x05\x06")

func commentHasAmbiguousEOCD(comment string) bool {
	if len(comment) > max16 {
		return true
	}
	buf := make([]byte, 0, 2+len(comment))
	buf = binary.LittleEndian.AppendUint16(buf, uint16(len(comment)))
	buf = append(buf, comment...)
	return bytes.Contains(buf, eocdSignatureBytes)
}

type zipRecord []byte

func (r zipRecord) u16(fields ...uint16) zipRecord {
	for _, value := range fields {
		r = binary.LittleEndian.AppendUint16(r, value)
	}
	return r
}

func (r zipRecord) u32(fields ...uint32) zipRecord {
	for _, value := range fields {
		r = binary.LittleEndian.AppendUint32(r, value)
	}
	return r
}

func (r zipRecord) u64(fields ...uint64) zipRecord {
	for _, value := range fields {
		r = binary.LittleEndian.AppendUint64(r, value)
	}
	return r
}

type fileStats struct {
	uncompressed, compressed uint64
	crc                      uint32
}

type entryHeader struct {
	name    string
	comment string
	method  CompressionMethod
	dosTime uint32
	version uint16
	flags   uint16
	offset  uint64
}

func (h entryHeader) zip64LocalExtra(stats fileStats, forced bool) zipRecord {
	if !forced && stats.uncompressed < max32 && stats.compressed < max32 {
		return nil
	}
	// APPNOTE 4.5.3: Local File Header ZIP64 extra field MUST include both original
	// and compressed sizes and MUST NOT include the relative header offset.
	extra := make(zipRecord, 0, 20).u16(0x0001, 16)
	return extra.u64(stats.uncompressed, stats.compressed)
}

func (h entryHeader) zip64CentralExtra(stats fileStats) zipRecord {
	var payload zipRecord
	if stats.uncompressed >= max32 {
		payload = payload.u64(stats.uncompressed)
	}
	if stats.compressed >= max32 {
		payload = payload.u64(stats.compressed)
	}
	if h.offset >= max32 {
		payload = payload.u64(h.offset)
	}
	if len(payload) == 0 {
		return nil
	}
	extra := make(zipRecord, 0, len(payload)+4).u16(0x0001, uint16(len(payload)))
	return append(extra, payload...)
}

func (h *entryHeader) local(stats fileStats, enableZip64 bool) (zipRecord, error) {
	force := enableZip64 && h.flags&BitZeroHeader != 0
	needsSizeZip64 := force || stats.uncompressed >= max32 || stats.compressed >= max32
	needsOffsetZip64 := h.offset >= max32
	if (needsSizeZip64 || needsOffsetZip64) && !enableZip64 {
		return nil, failure("local file header", ErrOverflow, "", nil)
	}
	extra := h.zip64LocalExtra(stats, force)
	if needsSizeZip64 || needsOffsetZip64 {
		h.version = VersionZip64
	}
	if h.flags&BitEFS != 0 {
		extra = extra.u16(0x5653, 0)
	}
	compressed := uint32(min(stats.compressed, max32))
	uncompressed := uint32(min(stats.uncompressed, max32))
	if needsSizeZip64 {
		compressed, uncompressed = max32, max32
	}
	if len(h.name) > max16 || len(extra) > max16 {
		return nil, failure("local file header", ErrOverflow, "field exceeds 65535 bytes", nil)
	}

	r := make(zipRecord, 0, localHeaderSize+len(h.name)+len(extra))
	r = r.u32(0x04034b50).u16(h.version, h.flags, uint16(h.method))
	r = r.u32(h.dosTime, stats.crc, compressed, uncompressed)
	r = r.u16(uint16(len(h.name)), uint16(len(extra)))
	r = append(r, h.name...)
	return append(r, extra...), nil
}

func (h entryHeader) descriptor(stats fileStats) zipRecord {
	if h.flags&BitZeroHeader == 0 {
		return nil
	}
	r := make(zipRecord, 0, 24).u32(0x08074b50, stats.crc)
	if h.version == VersionZip64 {
		return r.u64(stats.compressed, stats.uncompressed)
	}
	return r.u32(uint32(stats.compressed), uint32(stats.uncompressed))
}

func (h entryHeader) central(stats fileStats) (zipRecord, error) {
	extra := h.zip64CentralExtra(stats)
	if len(extra) != 0 && h.version != VersionZip64 {
		return nil, failure("central directory entry", ErrOverflow, "", nil)
	}
	if len(h.name) > max16 || len(extra) > max16 || len(h.comment) > max16 {
		return nil, failure("central directory entry", ErrOverflow, "field exceeds 65535 bytes", nil)
	}

	r := make(zipRecord, 0, centralHeaderSize+len(h.name)+len(extra)+len(h.comment))
	r = r.u32(0x02014b50).u16(VersionMadeBy, h.version, h.flags, uint16(h.method))
	r = r.u32(h.dosTime, stats.crc, uint32(min(stats.compressed, max32)), uint32(min(stats.uncompressed, max32)))
	r = r.u16(uint16(len(h.name)), uint16(len(extra)), uint16(len(h.comment)), 0, 0)
	r = r.u32(32, uint32(min(h.offset, max32)))
	r = append(r, h.name...)
	r = append(r, extra...)
	return append(r, h.comment...), nil
}

func endRecords(count, directoryStart, directorySize uint64, comment string, enableZip64 bool) (zipRecord, error) {
	var r zipRecord
	if len(comment) > max16 {
		return nil, failure("end of central directory", ErrOverflow, "comment exceeds 65535 bytes", nil)
	}
	if count >= max16 || directoryStart >= max32 || directorySize >= max32 {
		if !enableZip64 || directorySize > math.MaxUint64-directoryStart {
			return nil, failure("end of central directory", ErrOverflow, "", nil)
		}
		r = r.u32(0x06064b50).u64(44).u16(VersionMadeBy, VersionZip64).u32(0, 0)
		r = r.u64(count, count, directorySize, directoryStart)
		r = r.u32(0x07064b50, 0).u64(directoryStart + directorySize).u32(1)
	}
	n := uint16(min(count, max16))
	eocd := make(zipRecord, 0, 22+len(comment))
	eocd = eocd.u32(0x06054b50).u16(0, 0, n, n)
	eocd = eocd.u32(uint32(min(directorySize, max32)), uint32(min(directoryStart, max32))).u16(uint16(len(comment)))
	eocd = append(eocd, comment...)
	if bytes.Contains(eocd[4:], eocdSignatureBytes) {
		return nil, failure("end of central directory", ErrInvalidConfig, "ambiguous EOCD signature in record or comment", nil)
	}
	return append(r, eocd...), nil
}
