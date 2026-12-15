// Ported from stechstudio/laravel-zipstream 5.15.0 (MIT).

package laravelzipstream

// ZipStreaming is dispatched before output, as in PHP STS\ZipStream\Events\ZipStreaming.
type ZipStreaming struct {
	// OutputName is the download name.
	OutputName string
	// PredictedSize is the byte forecast when HasPredictedSize is true.
	PredictedSize uint64
	// HasPredictedSize indicates whether prediction succeeded.
	HasPredictedSize bool
	// Meta contains the builder's metadata.
	Meta map[string]any
	// FileCount counts the queued files, excluding directories.
	FileCount int
}

// ZipStreamed is dispatched after output succeeds, as in PHP STS\ZipStream\Events\ZipStreamed.
type ZipStreamed struct {
	// OutputName is the download name.
	OutputName string
	// Size is the number of bytes written.
	Size uint64
	// Meta contains the builder's metadata.
	Meta map[string]any
	// FileCount counts the queued files, excluding directories.
	FileCount int
}

// ZipSizePredictionFailed corresponds to PHP STS\ZipStream\Events\ZipSizePredictionFailed.
type ZipSizePredictionFailed struct {
	// OutputName is the download name.
	OutputName string
	// Expected is the predicted size, or zero when prediction failed.
	Expected uint64
	// Actual is the number of bytes written, possibly a partial archive.
	Actual uint64
	// Err describes the prediction failure or mismatch.
	Err error
}
