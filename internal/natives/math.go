package natives

import (
	"errors"
	"fmt"
	"math"
)

func init() {
	// float1 wraps a function of one Float
	float1 := func(name string, f func(float64) float64) Native {
		return Native{name, 1, func(c *Context, args []Value) (Value, error) {
			x, err := argFloat(args, 0)
			if err != nil {
				return nil, err
			}
			return float64(f(x)), nil
		}}
	}
	// toInt wraps a function that rounds a Float to an Int
	toInt := func(name string, f func(float64) float64) Native {
		return Native{name, 1, func(c *Context, args []Value) (Value, error) {
			x, err := argFloat(args, 0)
			if err != nil {
				return nil, err
			}
			r := f(x)
			if math.IsNaN(r) || r < float64(MinInt) || r > float64(MaxInt) {
				return nil, fmt.Errorf("%v does not fit in an Int", x)
			}
			return int64(int64(r)), nil
		}}
	}
	float2 := func(name string, f func(a, b float64) float64) Native {
		return Native{name, 2, func(c *Context, args []Value) (Value, error) {
			a, err := argFloat(args, 0)
			if err != nil {
				return nil, err
			}
			b, err := argFloat(args, 1)
			if err != nil {
				return nil, err
			}
			return float64(f(a, b)), nil
		}}
	}

	register("std.math",
		Native{"toFloat", 1, func(c *Context, args []Value) (Value, error) {
			n, err := argInt(args, 0)
			if err != nil {
				return nil, err
			}
			return float64(float64(n)), nil
		}},
		toInt("floor", math.Floor),
		toInt("ceil", math.Ceil),
		toInt("round", math.Round),
		toInt("trunc", math.Trunc),
		Native{"sqrt", 1, func(c *Context, args []Value) (Value, error) {
			x, err := argFloat(args, 0)
			if err != nil {
				return nil, err
			}
			if x < 0 {
				return nil, fmt.Errorf("the square root of %v is not a number", x)
			}
			return float64(math.Sqrt(x)), nil
		}},
		float1("sin", math.Sin),
		float1("cos", math.Cos),
		float1("tan", math.Tan),
		float1("exp", math.Exp),
		Native{"log", 1, func(c *Context, args []Value) (Value, error) {
			x, err := argFloat(args, 0)
			if err != nil {
				return nil, err
			}
			if x <= 0 {
				return nil, fmt.Errorf("the logarithm of %v is not a number", x)
			}
			return float64(math.Log(x)), nil
		}},
		// base multiplied by itself exponent times, which fails as * does
		// when it goes past what an Int holds. It is here and not in the
		// library so that the failure is the program's line, where pow is
		// called
		Native{"pow", 2, func(c *Context, args []Value) (Value, error) {
			base, err := argInt(args, 0)
			if err != nil {
				return nil, err
			}
			exponent, err := argInt(args, 1)
			if err != nil {
				return nil, err
			}
			return powInt(base, exponent)
		}},
		float2("powf", math.Pow),
		float2("atan2", math.Atan2),
	)
}

// powInt is base to the power exponent, by squaring: about as many steps
// as the exponent has binary digits. A negative exponent gives 0, except
// for a base of 1 or -1.
func powInt(base, exponent int64) (Value, error) {
	if exponent < 0 {
		switch {
		case base == 1:
			return int64(1), nil
		case base == -1 && exponent%2 == 0:
			return int64(1), nil
		case base == -1:
			return int64(-1), nil
		}
		return int64(0), nil
	}
	result, factor := int64(1), base
	for left := exponent; left > 0; left /= 2 {
		ok := true
		if left%2 == 1 {
			if result, ok = mulInts(result, factor); !ok {
				return nil, errors.New("integer overflow")
			}
		}
		if left > 1 {
			if factor, ok = mulInts(factor, factor); !ok {
				return nil, errors.New("integer overflow")
			}
		}
	}
	return int64(result), nil
}

// mulInts multiplies two Ints, and says whether the product is one.
func mulInts(x, y int64) (int64, bool) {
	product := x * y
	small := uint64(x+1<<31) < 1<<32 && uint64(y+1<<31) < 1<<32
	if !small && x != 0 && product/x != y {
		return 0, false
	}
	return product, product >= MinInt && product <= MaxInt
}
