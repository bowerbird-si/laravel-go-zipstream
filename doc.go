// Package zipstream writes ZIP and ZIP64 archives to an io.Writer.
// It ports the streaming behavior of ZipStream\ZipStream and the entry path
// and queue behavior of STS\ZipStream. Use New to start an archive, AddFile
// or another entry method to append data, and Finish to write the directory.
//
// ModeSimulateStrict forecasts stored entries of known size without reading their
// payloads. ModeSimulateLax can read inputs to forecast compressed sizes. After
// Finish, ExecuteSimulation streams the archive to the configured output.
package zipstream
