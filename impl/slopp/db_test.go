package slopp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Host-level checks from CONFORMANCE §5 for databases (async step 6).

func TestDBFileAcrossTasks(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "app.db")
	it := NewInterp(1_000_000, 1000)
	open, err := it.NewCapability("db.open", []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	caps := map[string]Value{"db.open": open, "timeout": mustCap(t, it, "timeout")}
	v, err := it.RunSource(slashWindowsPaths(`
db = @db.open("`+file+`")
@db.exec(db, "create table t (n integer)")
{
  add: () -> @db.exec(db, "insert into t (n) values (1)"),
  count: () -> first(@db.query(db, "select count(*) as c from t")).c,
  slow: () -> @timeout(0.2, () -> @db.query(db, "with recursive r(i) as (select 1 union all select i + 1 from r) select count(*) from r")),
  close: () -> @db.close(db),
}
`), caps, filepath.Join(dir, "main.slopp"))
	if err != nil {
		t.Fatal(err)
	}
	r := v.(*VRecord)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if v, err := it.CallFunction(context.Background(), fnField(t, r, "add")); err != nil {
				t.Error(err)
			} else if f, ok := v.(*VFailure); ok {
				t.Error(f.Msg)
			}
		}()
	}
	wg.Wait()
	if v, _ := it.CallFunction(context.Background(), fnField(t, r, "count")); !Equal(v, VNumber(20)) {
		t.Errorf("count: %s", ToString(v))
	}
	v, err = it.CallFunction(context.Background(), fnField(t, r, "slow"))
	if f, ok := v.(*VFailure); err != nil || !ok || !strings.Contains(f.Msg, "timed out") {
		t.Errorf("slow query: %v %v", ToString(v), err)
	}
	if _, err := it.CallFunction(context.Background(), fnField(t, r, "close")); err != nil {
		t.Fatal(err)
	}
	// A second program sees the rows.
	code, out, errs := cli("--profile=none", "--caps=db.open:"+dir, "--caps=print", "-e",
		slashWindowsPaths(`d = @db.open("`+file+`")
@print(first(@db.query(d, "select count(*) as c from t")).c)
@db.close(d)`))
	if code != 0 || out != "20\n" {
		t.Errorf("reopen: %d %q %q", code, out, errs)
	}
}

func TestDBGrants(t *testing.T) {
	if code, _, errs := cli("--caps=db.open:ftp://x", "caps"); code != 2 || !strings.Contains(errs, "postgres://") {
		t.Errorf("bad scope: %d %q", code, errs)
	}
	for _, p := range Profiles {
		if _, out, _ := cli("--profile="+p, "caps"); strings.Contains(out, "db.open") {
			t.Errorf("profile %s grants db.open", p)
		}
	}
}

// TestDBPostgres runs against SLOPP_TEST_POSTGRES (a postgres:// URL) when set.
func TestDBPostgres(t *testing.T) {
	url := os.Getenv("SLOPP_TEST_POSTGRES")
	if url == "" {
		t.Skip("set SLOPP_TEST_POSTGRES=postgres://... to run")
	}
	host := url[:strings.Index(url[len("postgres://"):]+"/", "/")+len("postgres://")]
	if at := strings.LastIndex(host, "@"); at >= 0 {
		host = "postgres://" + host[at+1:]
	}
	code, out, errs := cli("--profile=none", "--caps=print,db.open:"+host, "-e", `
db = @db.open("`+url+`")
@db.exec(db, "drop table if exists slopp_t")
@db.exec(db, "create table slopp_t (id serial primary key, name text not null, admin boolean, at timestamptz)")
@print(@db.query(db, "insert into slopp_t (name, admin, at) values ($1, $2, '2024-05-01T13:00:00Z') returning id", ["Ana", true]))
@print(@db.exec(db, "insert into slopp_t (name) values ($1)", ["Bo"]))
@print(@db.query(db, "select name, admin, at from slopp_t order by id"))
@print(message!(@db.transaction(db, tx -> {
  @db.exec(tx, "insert into slopp_t (name) values ('Cy')")
  fail("undo")
})))
@print(first(@db.query(db, "select count(*) as n from slopp_t")).n)
@db.exec(db, "drop table slopp_t")
`)
	want := `[{id: 1}]
{changed: 1, last_id: nil}
[{name: "Ana", admin: true, at: "2024-05-01T13:00:00Z"}, {name: "Bo", admin: nil, at: nil}]
undo
2
`
	if code != 0 || out != want {
		t.Errorf("postgres: %d\n%s\n%s", code, out, errs)
	}
}
