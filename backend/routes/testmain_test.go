package routes_test

import (
	"os"
	"testing"

	"github.com/hugoschool/area/backend/internal/testdb"
)

func TestMain(m *testing.M) {
	os.Exit(testdb.Main(m, "../.env"))
}
