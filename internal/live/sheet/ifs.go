package sheet

// ifs calls f with each cell of target (or with an empty value when target is nil) where every
// (range, criterion) pair matches; all ranges must have one shape.
func (ev *evaluator) ifs(target *node, pairs []*node, f func(Value) Value) Value {
	if len(pairs) == 0 || len(pairs)%2 != 0 {
		return errV("#VALUE!")
	}
	var shape *rangeRef
	if target != nil {
		rr, e := refArg(target)
		if isErr(e) {
			return e
		}
		shape = rr
	}
	ranges := make([]*rangeRef, 0, len(pairs)/2)
	tests := make([]func(Value) bool, 0, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		rr, e := refArg(pairs[i])
		if isErr(e) {
			return e
		}
		if shape == nil {
			shape = rr
		}
		if rr.rows() != shape.rows() || rr.cols() != shape.cols() {
			return errV("#VALUE!")
		}
		c := ev.eval(pairs[i+1])
		if isErr(c) {
			return c
		}
		ranges, tests = append(ranges, rr), append(tests, criterion(c))
	}
	ev.charge(shape.rows() * shape.cols() * compareCost * len(ranges))
	for r := 0; r < shape.rows(); r++ {
		for k := 0; k < shape.cols(); k++ {
			ok := true
			for i, rr := range ranges {
				if ok = tests[i](ev.cellAt(rr.sc, rr.r0+r, rr.c0+k)); !ok {
					break
				}
			}
			if !ok {
				continue
			}
			v := empty
			if target != nil {
				v = ev.cellAt(shape.sc, shape.r0+r, shape.c0+k)
			}
			if e := f(v); isErr(e) {
				return e
			}
		}
	}
	return Value{}
}

// numIn adds a matching cell's number; an error cell stops with that error, other values are skipped.
func numIn(add func(float64)) func(Value) Value {
	return func(v Value) Value {
		switch v.Kind {
		case KindErr:
			return v
		case KindNum:
			add(v.Num)
		}
		return Value{}
	}
}

func fnSumIfs(ev *evaluator, args []*node) Value {
	s := 0.0
	if e := ev.ifs(args[0], args[1:], numIn(func(x float64) { s += x })); isErr(e) {
		return e
	}
	return numV(s)
}

func fnCountIfs(ev *evaluator, args []*node) Value {
	n := 0
	if e := ev.ifs(nil, args, func(Value) Value { n++; return Value{} }); isErr(e) {
		return e
	}
	return numV(float64(n))
}

func fnAverageIfs(ev *evaluator, args []*node) Value {
	s, n := 0.0, 0
	if e := ev.ifs(args[0], args[1:], numIn(func(x float64) { s += x; n++ })); isErr(e) {
		return e
	}
	if n == 0 {
		return errV("#DIV/0!")
	}
	return numV(s / float64(n))
}
