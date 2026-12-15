// Ported from maennchen/zipstream-php 3.2.2 (MIT) and stechstudio/laravel-zipstream 5.15.0 (MIT).

package zipstream

import (
	"path"
	"strconv"
	"strings"
)

// QueueEntry holds an archive path and its associated value for STS\ZipStream\Queue.
type QueueEntry[T any] struct {
	// ZipPath is the safe entry path after conflict resolution.
	ZipPath string
	// Value is the queued item.
	Value T
}

// ConflictQueue is an insertion-ordered STS\ZipStream\Queue.
// Use NewConflictQueue for case-insensitive matching by default.
type ConflictQueue[T any] struct {
	// Strategy controls how duplicates are handled.
	Strategy ConflictStrategy
	// CaseInsensitive matches ZIP paths without regard to ASCII case.
	// Set it before inserting the first item.
	CaseInsensitive bool

	entries    []QueueEntry[T]
	index      map[string]int
	nextSuffix map[string]int
}

// NewConflictQueue creates an empty STS\ZipStream\Queue with case-insensitive matching.
func NewConflictQueue[T any](strategy ConflictStrategy) *ConflictQueue[T] {
	return &ConflictQueue[T]{Strategy: strategy, CaseInsensitive: true}
}

func (q *ConflictQueue[T]) key(name string) string {
	if !q.CaseInsensitive {
		return name
	}
	for i := 0; i < len(name); i++ {
		if name[i] >= 'A' && name[i] <= 'Z' {
			var key strings.Builder
			key.Grow(len(name))
			key.WriteString(name[:i])
			for ; i < len(name); i++ {
				b := name[i]
				if b >= 'A' && b <= 'Z' {
					b += 'a' - 'A'
				}
				key.WriteByte(b)
			}
			return key.String()
		}
	}
	return name
}

// Add inserts an item as in STS\ZipStream\Queue::addItem.
// It returns the resolved path and whether the queue accepted the item.
func (q *ConflictQueue[T]) Add(zipPath string, value T) (string, bool, error) {
	name, err := FilterFilename(zipPath)
	if err != nil {
		return "", false, err
	}
	key := q.key(name)
	if i, exists := q.index[key]; exists {
		switch q.Strategy {
		case ConflictReplace:
			q.entries[i] = QueueEntry[T]{ZipPath: name, Value: value}
			return name, true, nil
		case ConflictRename:
			candidate, number := q.uniqueZipPath(name)
			name, err = FilterFilename(candidate)
			if err != nil {
				return "", false, err
			}
			if q.nextSuffix == nil {
				q.nextSuffix = make(map[string]int)
			}
			q.nextSuffix[key] = number + 1
			key = q.key(name)
		default:
			return q.entries[i].ZipPath, false, nil
		}
	}
	if q.index == nil {
		q.index = make(map[string]int)
	}
	q.index[key] = len(q.entries)
	q.entries = append(q.entries, QueueEntry[T]{ZipPath: name, Value: value})
	return name, true, nil
}

// Len returns the number of queued entries in constant time.
func (q *ConflictQueue[T]) Len() int { return len(q.entries) }

// Get returns the existing queued entry for zipPath in constant time.
func (q *ConflictQueue[T]) Get(zipPath string) (QueueEntry[T], bool) {
	if i, exists := q.index[q.key(zipPath)]; exists {
		return q.entries[i], true
	}
	return QueueEntry[T]{}, false
}

// PlanAdd resolves how Add would handle zipPath without mutating the queue.
// When accepted is true and replaced is non-nil, Add would overwrite that entry.
func (q *ConflictQueue[T]) PlanAdd(zipPath string) (resolved string, accepted bool, replaced *QueueEntry[T], err error) {
	name, err := FilterFilename(zipPath)
	if err != nil {
		return "", false, nil, err
	}
	key := q.key(name)
	if i, exists := q.index[key]; exists {
		switch q.Strategy {
		case ConflictReplace:
			existing := q.entries[i]
			return name, true, &existing, nil
		case ConflictRename:
			candidate, _ := q.uniqueZipPath(name)
			name, err = FilterFilename(candidate)
			if err != nil {
				return "", false, nil, err
			}
			return name, true, nil, nil
		default:
			return q.entries[i].ZipPath, false, nil, nil
		}
	}
	return name, true, nil, nil
}

// Entries returns a snapshot of the queue in archive order.
func (q *ConflictQueue[T]) Entries() []QueueEntry[T] {
	return append([]QueueEntry[T](nil), q.entries...)
}

// UniqueZipPath finds a free numbered name as in STS\ZipStream\Queue::uniqueZipPath.
// For example, "docs/report.pdf" becomes "docs/report_1.pdf" if that suffix is free.
func (q *ConflictQueue[T]) UniqueZipPath(zipPath string) string {
	name, _ := q.uniqueZipPath(zipPath)
	return name
}

func (q *ConflictQueue[T]) uniqueZipPath(zipPath string) (string, int) {
	name := strings.TrimSuffix(zipPath, "/")
	extension := path.Ext(name)
	base := strings.TrimSuffix(name, extension)
	suffix := strings.TrimSuffix(extension, ".") + strings.TrimPrefix(zipPath, name)
	pattern := q.key(zipPath)
	for i := max(q.nextSuffix[pattern], 1); ; i++ {
		candidate := base + "_" + strconv.Itoa(i) + suffix
		if _, exists := q.index[q.key(candidate)]; !exists {
			return candidate, i
		}
	}
}

// Has reports whether the normalized ZIP path is queued, as in STS\ZipStream\Queue::has.
func (q *ConflictQueue[T]) Has(zipPath string) bool {
	_, exists := q.index[q.key(zipPath)]
	return exists
}
