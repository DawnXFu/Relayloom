package spike
import ("crypto/rand"; "encoding/hex"; "net"; "net/http"; "net/http/httptest"; "sync"; "testing"; "time"; "context"; "errors"; "io"; "strings")
type slot struct { mu sync.RWMutex; rev int; data string; token string; enabled bool }
func (s *slot) publish(rev int, data string) bool { s.mu.Lock(); defer s.mu.Unlock(); if rev < s.rev {return false}; s.rev=rev; s.data=data; return true }
func (s *slot) serve(w http.ResponseWriter,r *http.Request){s.mu.RLock(); defer s.mu.RUnlock(); if r.Method!="GET" || r.URL.Path!="/s/"+s.token || !s.enabled {http.NotFound(w,r);return}; w.Write([]byte(s.data))}
func token(t *testing.T) string {b:=make([]byte,32); if _,e:=rand.Read(b);e!=nil{t.Fatal(e)};return hex.EncodeToString(b)}
func TestPublication(t *testing.T){old:=strings.Repeat("a",32768);newer:=strings.Repeat("b",32768);s:=&slot{rev:1,data:old,token:token(t),enabled:true};server:=httptest.NewServer(http.HandlerFunc(s.serve));defer server.Close();host,_,e:=net.SplitHostPort(strings.TrimPrefix(server.URL,"http://"));if e!=nil||!net.ParseIP(host).IsLoopback(){t.Fatal(server.URL)}
get:=func(path string)(int,string){r,e:=http.Get(server.URL+path);if e!=nil{t.Error(e);return 0,""};defer r.Body.Close();b,e:=io.ReadAll(r.Body);if e!=nil{t.Error(e)};return r.StatusCode,string(b)}
path:="/s/"+s.token;if status,_:=get("/admin");status!=404{t.Fatal("management exposed")};if status,_:=get("/s/wrong");status!=404{t.Fatal("bad token")}
var wg sync.WaitGroup;for i:=0;i<16;i++{wg.Add(1);go func(){defer wg.Done();for j:=0;j<10;j++{status,b:=get(path);if status!=200||(b!=old&&b!=newer){t.Error("partial or unexpected data")}}}()};if !s.publish(2,newer)||s.publish(1,old){t.Fatal("stale publication")};wg.Wait()
s.mu.Lock();s.enabled=false;s.mu.Unlock();if status,_:=get(path);status!=404{t.Fatal("disabled")};s.mu.Lock();s.enabled=true;s.mu.Unlock();if status,b:=get(path);status!=200||b!=newer{t.Fatal("stable URL")};s.mu.Lock();s.token=token(t);s.mu.Unlock();if status,_:=get(path);status!=404{t.Fatal("old token")};if status,b:=get("/s/"+s.token);status!=200||b!=newer{t.Fatal("rotated URL")}}
func TestCancellation(t *testing.T){ctx,cancel:=context.WithTimeout(context.Background(),10*time.Millisecond);defer cancel();done:=make(chan error,1);go func(){<-ctx.Done();done<-ctx.Err()}();select{case err:=<-done:if !errors.Is(err,context.DeadlineExceeded){t.Fatal(err)};case <-time.After(time.Second):t.Fatal("not cancelled")}}

