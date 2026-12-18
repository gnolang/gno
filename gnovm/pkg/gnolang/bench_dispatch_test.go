package gnolang

import (
	"math"
	"testing"
)

func BenchmarkPrimitiveDispatch(b *testing.B) {
	m := &Machine{Stage: StageRun}
	count := TypedValue{T: UintType}
	count.SetUint(2)
	for _, pt := range []PrimitiveType{IntType, Float64Type} {
		left, right := TypedValue{T: pt}, TypedValue{T: pt}
		if pt == IntType {
			left.SetInt(19)
			right.SetInt(3)
		} else {
			left.SetFloat64(math.Float64bits(19.5))
			right.SetFloat64(math.Float64bits(3.25))
		}
		b.Run(pt.String()+"/add", func(b *testing.B) {
			for b.Loop() {
				v := left
				addAssign(nil, &v, &right)
			}
		})
		b.Run(pt.String()+"/mul", func(b *testing.B) {
			for b.Loop() {
				v := left
				mulAssign(&v, &right)
			}
		})
		b.Run(pt.String()+"/quo", func(b *testing.B) {
			for b.Loop() {
				v := left
				quoAssign(&v, &right)
			}
		})
		if pt == IntType {
			b.Run("int/rem", func(b *testing.B) {
				for b.Loop() {
					v := left
					remAssign(&v, &right)
				}
			})
			b.Run("int/shl", func(b *testing.B) {
				for b.Loop() {
					v := left
					shlAssign(m, &v, &count)
				}
			})
			b.Run("int/shr", func(b *testing.B) {
				for b.Loop() {
					v := left
					shrAssign(m, &v, &count)
				}
			})
			b.Run("int/lss", func(b *testing.B) {
				for b.Loop() {
					isLss(m, &left, &right)
				}
			})
		}
	}
	for _, pt := range []PrimitiveType{Int64Type, Float64Type} {
		b.Run(pt.String()+"/mapkey", func(b *testing.B) {
			v := TypedValue{T: pt}
			if pt == Float64Type {
				v.SetFloat64(math.Float64bits(3.25))
			} else {
				v.SetInt64(19)
			}
			var buf [8]byte
			for b.Loop() {
				v.MapKeyBytes(buf[:0])
			}
		})
	}
	for _, pt := range []PrimitiveType{IntType, Int64Type} {
		b.Run(pt.String()+"/convert", func(b *testing.B) {
			src := TypedValue{T: pt}
			if pt == IntType {
				src.SetInt(19)
			} else {
				src.SetInt64(19)
			}
			for b.Loop() {
				v := src
				v.ConvertGetInt()
			}
		})
	}
}
