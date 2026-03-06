package logging

import (
	"io"
	"os"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// New builds a zap.Logger writing to the provided sinks.
//
// - level controls the minimum enabled level.
// - toStderr controls whether logs also go to stderr.
// - extra is intended for the TUI Log panel (can be nil).
func New(level zapcore.Level, toStderr bool, extra io.Writer) (*zap.Logger, error) {
	encCfg := zap.NewProductionEncoderConfig()
	encCfg.TimeKey = "ts"
	encCfg.EncodeTime = zapcore.ISO8601TimeEncoder

	enc := zapcore.NewConsoleEncoder(encCfg)

	var cores []zapcore.Core
	if toStderr {
		stderrWS := zapcore.Lock(os.Stderr)
		cores = append(cores, zapcore.NewCore(enc, stderrWS, level))
	}
	if extra != nil {
		extraWS := zapcore.AddSync(extra)
		cores = append(cores, zapcore.NewCore(enc, extraWS, level))
	}
	if len(cores) == 0 {
		// No sinks: use a no-op logger.
		return zap.NewNop(), nil
	}

	core := zapcore.NewTee(cores...)
	return zap.New(core, zap.AddCaller(), zap.AddCallerSkip(1)), nil
}
