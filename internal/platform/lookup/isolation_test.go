package lookup

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Fixture: each shop uses the same references. A customer in the north
// may have a completely different order with that number in the south.
func TestOrderVisibilityMatrix(t *testing.T) {
	const customers = 16
	path := filepath.Join(t.TempDir(), "shops.sqlite")
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec("CREATE TABLE orders (telegram_id INTEGER, shop TEXT, reference TEXT, status TEXT, amount INTEGER, internal_note TEXT)")
	require.NoError(t, err)
	shops := []string{"north", "south"}
	ref := func(i int) string { return fmt.Sprintf("A-%02d", i) }
	status := func(shop string, i int) string { return fmt.Sprintf("%s-%02d", shop, i) }
	for _, shop := range shops {
		for i := 1; i <= customers; i++ {
			_, err = db.Exec("INSERT INTO orders VALUES (?,?,?,?,?,?)", i, shop, ref(i), status(shop, i), i, "PRIVATE")
			require.NoError(t, err)
		}
	}
	for _, shop := range shops {
		t.Run(shop, func(t *testing.T) {
			s := example()
			s.Driver = "sqlite"
			s.Schema = ""
			s.ScopeValue = shop
			tool, err := compile(s, path)
			require.NoError(t, err)
			for user := 1; user <= customers; user++ {
				for order := 1; order <= customers; order++ {
					out, err := tool.Read(t.Context(), int64(user), ref(order))
					if order != user {
						require.ErrorIs(t, err, ErrMissing, "buyer=%d order=%d", user, order)
						require.Empty(t, out)
						continue
					}
					require.NoError(t, err)
					require.Equal(t, fmt.Sprintf("Мой заказ\nСтатус: %s\nСумма: %d", status(shop, user), user), out)
				}
			}
		})
	}
}
