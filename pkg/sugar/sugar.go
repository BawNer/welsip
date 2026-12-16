package sugar

import "github.com/BawNer/gwan/pkg/ir"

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
	return TransformWithEnv(src, fileLabel, startLine, nil)
}

// TransformWithEnv runs all Go+ sugar passes using optional TypeEnv for implicit ctx,
// untyped .map(...) inference, and compile-time gwan.Map[Target](src) mapping.
func TransformWithEnv(src, fileLabel string, startLine int, env *TypeEnv) (Result, error) {
	code, deps := ExtractInjects(src, startLine)
	code, decs := ExtractDecorators(code, startLine)

	if env != nil {
		code = ThreadContext(code, env)
	}

	code, rtAsync, fmtAsync, err := DesugarAsync(code, fileLabel, startLine)
	if err != nil {
		return Result{}, err
	}

	code, err = DesugarArrowWithEnv(code, env)
	if err != nil {
		return Result{}, err
	}

	code, err = DesugarMapper(code, env)
	if err != nil {
		return Result{}, err
	}

	code, rtNullish := DesugarNullish(code)

	code, fmtTry, err := DesugarTryOp(code, fileLabel, startLine)
	if err != nil {
		return Result{}, err
	}

	return Result{
		Code:        code,
		Deps:        deps,
		Decorators:  decs,
		UsesRuntime: rtAsync || rtNullish,
		UsesFmt:     fmtAsync || fmtTry,
	}, nil
}
