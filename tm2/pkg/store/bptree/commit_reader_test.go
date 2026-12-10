package bptree

import (
	"errors"
	"fmt"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	bp "github.com/gnolang/gno/tm2/pkg/bptree"
	dbm "github.com/gnolang/gno/tm2/pkg/db"
	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/store/types"
)

// keepTwoRecent makes the commit of version v prune through v-3.
var keepTwoRecent = types.StoreOptions{PruningOptions: types.NewPruningOptions(2, 0)}

// commitVersion writes the value version i carries under "key" and commits.
func commitVersion(st *Store, i int64) types.CommitID {
	st.Set(nil, []byte("key"), fmt.Appendf(nil, "value at %d", i))
	return st.Commit()
}

// commitAlike commits version v on both stores and checks the hashes match.
func commitAlike(t *testing.T, st, twin *Store, v int64) {
	t.Helper()
	require.Equal(t, commitVersion(twin, v), commitVersion(st, v))
}

// newStoreAndTwin returns two stores that committed versions 1 to last alike.
func newStoreAndTwin(t *testing.T, last int64) (st, twin *Store) {
	t.Helper()
	st = StoreConstructor(memdb.NewMemDB(), keepTwoRecent).(*Store)
	twin = StoreConstructor(memdb.NewMemDB(), keepTwoRecent).(*Store)
	for v := int64(1); v <= last; v++ {
		commitAlike(t, st, twin, v)
	}
	return st, twin
}

// openReader registers a reader on version, as a proof query does.
func openReader(t *testing.T, st *Store, version int64) *bp.ImmutableTree {
	t.Helper()
	reader, err := st.mtree.GetImmutable(version)
	require.NoError(t, err)
	return reader
}

// TestCommitPrunesBelowOpenReaders checks a commit prunes only below the
// lowest version read, and the commits after the readers close prune the rest.
func TestCommitPrunesBelowOpenReaders(t *testing.T) {
	st, unread := newStoreAndTwin(t, 5)

	// Version 6 would prune through 3, which a reader holds.
	third := openReader(t, st, 3)
	commitAlike(t, st, unread, 6)
	require.Equal(t, []int{3, 4, 5, 6}, st.mtree.AvailableVersions())
	value, err := third.Get([]byte("key"))
	require.NoError(t, err)
	require.Equal(t, []byte("value at 3"), value)

	// Version 7 would prune through 4, which a reader holds.
	fourth, sixth := openReader(t, st, 4), openReader(t, st, 6)
	third.Close()
	commitAlike(t, st, unread, 7)
	require.Equal(t, []int{4, 5, 6, 7}, st.mtree.AvailableVersions())

	fourth.Close()
	sixth.Close()
	commitAlike(t, st, unread, 8)
	require.Equal(t, unread.mtree.AvailableVersions(), st.mtree.AvailableVersions())
}

// TestCommitPrunesPastReaderOnPrunedVersion checks a reader of a version
// already pruned holds back no prune.
func TestCommitPrunesPastReaderOnPrunedVersion(t *testing.T) {
	st, unread := newStoreAndTwin(t, 5)

	// An unregistered view of 3 outlives version 3, which commit 6 prunes.
	view, err := st.mtree.GetImmutableUnregistered(3)
	require.NoError(t, err)
	commitAlike(t, st, unread, 6)
	require.Equal(t, []int{4, 5, 6}, st.mtree.AvailableVersions())

	// The iterator registers 3, which is no longer stored.
	itr, err := view.Iterator(nil, nil, true)
	require.NoError(t, err)
	defer itr.Close()
	commitAlike(t, st, unread, 7)
	require.Equal(t, unread.mtree.AvailableVersions(), st.mtree.AvailableVersions())
}

// readerBeforePruneTree registers a reader on DeleteVersionsTo's version
// just before pruning.
type readerBeforePruneTree struct {
	Tree
	reader *bp.ImmutableTree
}

func (tree *readerBeforePruneTree) DeleteVersionsTo(version int64) error {
	reader, err := tree.GetImmutableTree(version)
	if err != nil {
		return err
	}
	tree.reader = reader
	return tree.Tree.DeleteVersionsTo(version)
}

// TestCommitLeavesRangeReadDuringPrune checks a reader registering just
// before the prune leaves the range for the next commit.
func TestCommitLeavesRangeReadDuringPrune(t *testing.T) {
	st, unread := newStoreAndTwin(t, 5)

	tree := &readerBeforePruneTree{Tree: st.tree}
	st.tree = tree
	commitAlike(t, st, unread, 6)
	require.Equal(t, []int{3, 4, 5, 6}, st.mtree.AvailableVersions())

	st.tree = tree.Tree
	tree.reader.Close()
	commitAlike(t, st, unread, 7)
	require.Equal(t, unread.mtree.AvailableVersions(), st.mtree.AvailableVersions())
}

// TestCommitWhileProofQueriesRun commits while proof queries run: nothing
// panics, and each query answers its height's value or the missing version.
func TestCommitWhileProofQueriesRun(t *testing.T) {
	const (
		commits = 200
		callers = 4
	)
	st, unqueried := newStoreAndTwin(t, 3)

	var (
		latest   atomic.Int64
		stop     atomic.Bool
		answered atomic.Int64
		wg       sync.WaitGroup
	)
	latest.Store(3)
	for c := range callers {
		rng := rand.New(rand.NewSource(int64(c)))
		wg.Go(func() {
			for !stop.Load() {
				// Never 0, which Query resolves from the tree's version
				// unsynchronised.
				height := max(latest.Load()-rng.Int63n(4), 1)
				res := st.Query(makeQuery("/key", []byte("key"), height, true))
				if res.Log != "" {
					if res.Log != bp.ErrVersionDoesNotExist.Error() || res.Value != nil || res.Proof != nil {
						t.Errorf("query at %d answered log %q, value %q, proof %v", height, res.Log, res.Value, res.Proof)
					}
					continue
				}
				if string(res.Value) != fmt.Sprintf("value at %d", height) || res.Proof == nil {
					t.Errorf("query at %d answered %q, proof %v", height, res.Value, res.Proof)
				}
				answered.Add(1)
			}
		})
	}

	for v := int64(4); v <= commits; v++ {
		commitAlike(t, st, unqueried, v)
		latest.Store(v)
	}
	stop.Store(true)
	wg.Wait()
	require.Positive(t, answered.Load())

	commitAlike(t, st, unqueried, commits+1)
	require.Equal(t, unqueried.mtree.AvailableVersions(), st.mtree.AvailableVersions())
}

// pruneAfterVersionCheckTree prunes through the version VersionExists is
// asked about, after reading its answer.
type pruneAfterVersionCheckTree struct {
	Tree
}

func (tree pruneAfterVersionCheckTree) VersionExists(version int64) bool {
	exists := tree.Tree.VersionExists(version)
	if err := tree.Tree.DeleteVersionsTo(version); err != nil {
		panic(err)
	}
	return exists
}

// TestProofQueryAnswersVersionPrunedAfterCheck checks a proof query answers
// a version pruned after its check as missing, and leaves no reader.
func TestProofQueryAnswersVersionPrunedAfterCheck(t *testing.T) {
	st, _ := newStoreAndTwin(t, 5)
	require.Equal(t, []int{3, 4, 5}, st.mtree.AvailableVersions())

	unwrapped := st.tree
	st.tree = pruneAfterVersionCheckTree{unwrapped}
	res := st.Query(makeQuery("/key", []byte("key"), 3, true))
	st.tree = unwrapped
	require.Equal(t, []int{4, 5}, st.mtree.AvailableVersions())
	require.Equal(t, bp.ErrVersionDoesNotExist.Error(), res.Log)
	require.Nil(t, res.Value)
	require.Nil(t, res.Proof)

	res = st.Query(makeQuery("/key", []byte("key"), 4, true))
	require.Empty(t, res.Log)
	require.Equal(t, []byte("value at 4"), res.Value)
	require.NotNil(t, res.Proof)
	_, held := st.mtree.LowestVersionWithReaders()
	require.False(t, held)
}

// TestQueryWithoutProofAnswersVersionPrunedAfterCheck checks a query without
// proof answers a version pruned after its check as missing, not absent.
func TestQueryWithoutProofAnswersVersionPrunedAfterCheck(t *testing.T) {
	st, _ := newStoreAndTwin(t, 5)

	unwrapped := st.tree
	st.tree = pruneAfterVersionCheckTree{unwrapped}
	res := st.Query(makeQuery("/key", []byte("key"), 3, false))
	st.tree = unwrapped
	require.Equal(t, []int{4, 5}, st.mtree.AvailableVersions())
	require.Equal(t, bp.ErrVersionDoesNotExist.Error(), res.Log)
	require.Nil(t, res.Value)

	res = st.Query(makeQuery("/key", []byte("absent"), 4, false))
	require.Empty(t, res.Log)
	require.Nil(t, res.Value)
	res = st.Query(makeQuery("/key", []byte("key"), 4, false))
	require.Empty(t, res.Log)
	require.Equal(t, []byte("value at 4"), res.Value)
}

var errNodeRead = errors.New("node read failed")

// nodeReadFailingDB fails every read of a tree node record while armed.
type nodeReadFailingDB struct {
	dbm.DB
	armed atomic.Bool
}

func (db *nodeReadFailingDB) Get(key []byte) ([]byte, error) {
	if db.armed.Load() && len(key) > 0 && key[0] == bp.PrefixNode {
		return nil, errNodeRead
	}
	return db.DB.Get(key)
}

// TestCommitPanicsOnPruneReadFailure checks a prune failing on the database
// still panics.
func TestCommitPanicsOnPruneReadFailure(t *testing.T) {
	db := &nodeReadFailingDB{DB: memdb.NewMemDB()}
	// No node cache, so the prune reads the nodes it walks from db.
	st := UnsafeNewStore(bp.NewMutableTreeWithDB(db, 0, bp.NewNopLogger()), keepTwoRecent)
	for v := int64(1); v <= 5; v++ {
		commitVersion(st, v)
	}

	st.Set(nil, []byte("key"), []byte("value at 6"))
	db.armed.Store(true)
	defer func() {
		err, _ := recover().(error)
		require.ErrorIs(t, err, errNodeRead)
	}()
	st.Commit()
}
