package gnolang

import (
	"testing"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/stretchr/testify/require"
)

// The mut mark of a stored func type is saved, and one without it saves the
// bytes it always did.
func TestMutFuncMarkSaved(t *testing.T) {
	plain, marked := FuncType{}, FuncType{Mut: true}
	require.Empty(t, amino.MustMarshal(plain))
	require.NotContains(t, string(amino.MustMarshalJSON(plain)), "Mut")
	var got FuncType
	amino.MustUnmarshal(amino.MustMarshal(marked), &got)
	require.True(t, got.Mut)
	got = FuncType{}
	amino.MustUnmarshalJSON(amino.MustMarshalJSON(marked), &got)
	require.True(t, got.Mut)
	require.True(t, refOrCopyType(&marked).(*FuncType).Mut)
	require.Equal(t, plain.TypeID(), marked.TypeID())
}

// A read-only view and the mut form of a func type are each other's undoing,
// and a copied type expression keeps its mark.
func TestMutFuncViews(t *testing.T) {
	ro := ROProject(&FuncType{Mut: true}).(*FuncType)
	require.False(t, ro.Mut)
	require.True(t, ro.roFromMut)
	mt := WithMut(ro).(*FuncType)
	require.True(t, mt.Mut)
	require.False(t, mt.roFromMut)
	require.True(t, (&FuncTypeExpr{isMut: true}).Copy().(*FuncTypeExpr).isMut)

	// Double ROProject on a named `mut MyF` must preserve roFromMut and the RO clone.
	myF := &DeclaredType{PkgPath: "gno.land/r/demo/t", Name: "MyF", Base: &FuncType{}}
	mutMyF := WithMut(myF)
	ro1 := ROProject(mutMyF).(*DeclaredType)
	ro2 := ROProject(ro1).(*DeclaredType)
	require.False(t, ro2.isMut)
	require.Equal(t, myF, ro2.orig)
	require.True(t, ro2.Base.(*FuncType).roFromMut)
	require.False(t, ro2.Base.(*FuncType).Mut)
	require.False(t, isPlainNonMutFunc(nil, ro2))
}

// Only a checked call whose static type says mut may let a mut func write;
// gno 0.9 code and native callers leave no static type.
func TestMutFuncErased(t *testing.T) {
	lit := &FuncLitExpr{}
	call := func(ft *FuncType) *CallExpr { return &CallExpr{valueFT: ft} }
	require.False(t, mutFuncErased(nil, lit)) // not a mut func
	lit.SetAttribute(ATTR_V3_MUT_LIT, true)
	require.True(t, mutFuncErased(nil, lit))
	require.True(t, mutFuncErased(call(nil), lit))
	require.True(t, mutFuncErased(call(&FuncType{}), lit))
	require.False(t, mutFuncErased(call(&FuncType{Mut: true}), lit))
}
