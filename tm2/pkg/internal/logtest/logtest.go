// Package logtest builds, for tests, the loggers a gnoland node logs through,
// so a test can measure a line as an operator's disk receives it. tm2 cannot
// import gno.land/pkg/log, so each mirrors its namesake there by hand.
package logtest

import (
	"io"
	"log/slog"

	"go.uber.org/zap"
	"go.uber.org/zap/exp/zapslog"
	"go.uber.org/zap/zapcore"
)

// ZapJSON mirrors gno.land/pkg/log.NewZapJSONLogger wrapped by ZapLoggerToSlog,
// what gnoland start builds with --log-format json, at debug level, the level
// it starts at by default.
func ZapJSON(w io.Writer) *slog.Logger {
	return newZap(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), w)
}

// ZapConsole mirrors gno.land/pkg/log.NewZapConsoleLogger, gnoland start's
// default format, its level and name encoders aside, at debug level.
func ZapConsole(w io.Writer) *slog.Logger {
	return newZap(zapcore.NewConsoleEncoder(zap.NewDevelopmentEncoderConfig()), w)
}

func newZap(enc zapcore.Encoder, w io.Writer) *slog.Logger {
	return slog.New(zapslog.NewHandler(zapcore.NewCore(enc, zapcore.AddSync(w), zapcore.DebugLevel)))
}
