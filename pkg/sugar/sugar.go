package sugar

import (
	"fmt"

	"github.com/BawNer/welsip/pkg/ir"
)

// Options toggles individual Go+ syntactic sugar passes for forward Go compatibility.
type Options struct {
	TryOp       bool
	Async       bool
	Arrow       bool
	Nullish     bool
	ImplicitCtx bool
	Mapper      bool
}

// DefaultOptions returns the standard "2026" edition sugar settings.
func DefaultOptions() Options {
	return Options{
		TryOp:       true,
		Async:       true,
		Arrow:       true,
		Nullish:     true,
		ImplicitCtx: true,
		Mapper:      true,
	}
}

// OptionsForEdition resolves default sugar options for a named welsip edition.
// Standard Go ("pure-go") is the default; "2026" opts into Go+ syntax sugar.
func OptionsForEdition(edition string) (Options, error) {
	switch edition {
	case "", "pure-go":
		return Options{}, nil
	case "2026":
		return DefaultOptions(), nil
	default:
		return Options{}, fmt.Errorf("unknown welsip edition %q (supported: \"pure-go\", \"2026\")", edition)
	}
}

// Result holds the desugared Go code and metadata extracted from a Go+ block.
type Result struct {
	Code        string
	Deps        []ir.InjectedDep
	Decorators  []ir.Decorator
	UsesRuntime bool
	UsesFmt     bool
}

// Transform runs all Go+ sugar passes in deterministic order.
func Transform(src, fileLabel string, startLine int) (Result, error) {
	return TransformWithOptions(src, fileLabel, startLine, nil, DefaultOptions())
}

// TransformWithEnv runs all Go+ sugar passes using optional TypeEnv for implicit ctx,
// untyped .map(...) inference, and compile-time welsip.Map[Target](src) mapping.
func TransformWithEnv(src, fileLabel string, startLine int, env *TypeEnv) (Result, error) {
	return TransformWithOptions(src, fileLabel, startLine, env, DefaultOptions())
}

// TransformWithOptions runs Go+ sugar passes controlled by opts.
func TransformWithOptions(src, fileLabel string, startLine int, env *TypeEnv, opts Options) (Result, error) {
	code, deps := ExtractInjects(src, startLine)
	code, decs := ExtractDecorators(code, startLine)

	if env != nil && opts.ImplicitCtx {
		code = ThreadContext(code, env)
	}

	var rtAsync, fmtAsync, rtNullish, fmtTry bool
	var err error

	if opts.Async {
		code, rtAsync, fmtAsync, err = DesugarAsync(code, fileLabel, startLine)
		if err != nil {
			return Result{}, err
		}
	}

	if opts.Arrow {
		code, err = DesugarArrowWithEnv(code, env)
		if err != nil {
			return Result{}, err
		}
	}

	if opts.Mapper {
		code, err = DesugarMapper(code, env)
		if err != nil {
			return Result{}, err
		}
	}

	if opts.Nullish {
		code, rtNullish = DesugarNullish(code)
	}

	if opts.TryOp {
		code, fmtTry, err = DesugarTryOp(code, fileLabel, startLine)
		if err != nil {
			return Result{}, err
		}
	}

	return Result{
		Code:        code,
		Deps:        deps,
		Decorators:  decs,
		UsesRuntime: rtAsync || rtNullish,
		UsesFmt:     fmtAsync || fmtTry,
	}, nil
}
