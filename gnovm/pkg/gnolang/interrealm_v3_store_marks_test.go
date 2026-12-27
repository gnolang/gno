package gnolang

import (
	"testing"

	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/require"
)

// A mut form shares its declaration's TypeID: storing it must store the
// declaration, or every later reader of that id would see the type as mut.
func TestInterrealmV3SetTypeStoresDeclaration(t *testing.T) {
	db := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
	dt := &DeclaredType{PkgPath: "gno.land/p/demo/x", Name: "T", Base: &PointerType{Elt: IntType}}
	NewStore(nil, db, db).SetType(WithMut(dt))
	got := NewStore(nil, db, db).GetType(dt.TypeID())
	require.False(t, IsMutType(got), "stored declaration must not carry the mut mark")
}
