package spike
import("database/sql";"path/filepath";"testing";"context";"time";_ "modernc.org/sqlite")
func TestSQLite(t *testing.T){p:=filepath.Join(t.TempDir(),"test.db"); dsn:="file:"+filepath.ToSlash(p)+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)";db,e:=sql.Open("sqlite",dsn);if e!=nil{t.Fatal(e)};db.SetMaxOpenConns(4)
must:=func(q string){t.Helper();if _,e:=db.Exec(q);e!=nil{t.Fatal(e)}};must("CREATE TABLE parent(id INTEGER PRIMARY KEY)");must("CREATE TABLE child(id INTEGER REFERENCES parent(id))");must("CREATE TABLE artifact(id INTEGER PRIMARY KEY,rev INTEGER,data TEXT)");must("INSERT INTO artifact VALUES(1,1,'old')")
ctx:=context.Background();c1,e:=db.Conn(ctx);if e!=nil{t.Fatal(e)};defer c1.Close();c2,e:=db.Conn(ctx);if e!=nil{t.Fatal(e)};defer c2.Close();for _,c:=range []*sql.Conn{c1,c2}{var fk int;if e:=c.QueryRowContext(ctx,"PRAGMA foreign_keys").Scan(&fk);e!=nil||fk!=1{t.Fatal("foreign keys not set",e,fk)};if _,e:=c.ExecContext(ctx,"INSERT INTO child VALUES(99)");e==nil{t.Fatal("invalid foreign key accepted")}}
tx,e:=c1.BeginTx(ctx,nil);if e!=nil{t.Fatal(e)};if _,e=tx.Exec("UPDATE artifact SET rev=2,data='new' WHERE id=1");e!=nil{t.Fatal(e)};var data string;if e=c2.QueryRowContext(ctx,"SELECT data FROM artifact WHERE id=1").Scan(&data);e!=nil||data!="old"{t.Fatal(e,data)};if e=tx.Rollback();e!=nil{t.Fatal(e)};if e=c2.QueryRowContext(ctx,"SELECT data FROM artifact WHERE id=1").Scan(&data);e!=nil||data!="old"{t.Fatal(e,data)}
must("UPDATE artifact SET rev=2,data='new' WHERE id=1 AND rev=1");res,e:=db.Exec("UPDATE artifact SET rev=1,data='old' WHERE id=1 AND rev<1");if e!=nil{t.Fatal(e)};n,_:=res.RowsAffected();if n!=0{t.Fatal("stale update")};c1.Close();c2.Close();db.Close()
db,e=sql.Open("sqlite",dsn);if e!=nil{t.Fatal(e)};defer db.Close();if e=db.QueryRow("SELECT data FROM artifact WHERE id=1").Scan(&data);e!=nil||data!="new"{t.Fatal(e,data)}
cancelctx,cancel:=context.WithTimeout(ctx,time.Nanosecond);defer cancel();<-cancelctx.Done();if _,e=db.ExecContext(cancelctx,"SELECT 1");e==nil{t.Fatal("cancelled query unexpectedly succeeded")}
}

