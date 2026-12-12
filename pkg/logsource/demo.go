package logsource

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/user/log-explorer-tui/pkg/filterlang"
)

// Demo projects. The last two always fail, to show the error screens.
const (
	DemoProject        = "demo-shop-prod"
	DemoStagingProject = "demo-shop-staging"
	DemoNoAccess       = "demo-no-access"
	DemoOverQuota      = "demo-over-quota"
)

// Demo is an offline Source with generated entries. It evaluates filters
// locally with filterlang, so queries behave roughly like the real thing,
// and it keeps producing a few new entries every few seconds so that
// follow mode has something to show.
type Demo struct {
	Latency time.Duration
	Now     func() time.Time

	mu       sync.Mutex
	projects map[string]*demoProject
}

type demoProject struct {
	name     string
	entries  []map[string]any // newest first
	r        *rand.Rand
	services []service
	newest   time.Time
}

// NewDemo generates entries ending at now.
func NewDemo(now time.Time) *Demo {
	return &Demo{
		Latency: 300 * time.Millisecond,
		Now:     time.Now,
		projects: map[string]*demoProject{
			DemoProject:        newDemoProject(DemoProject, now, 3000, 1),
			DemoStagingProject: newDemoProject(DemoStagingProject, now, 400, 2),
		},
	}
}

// ListProjects implements ProjectLister.
func (d *Demo) ListProjects(ctx context.Context) ([]string, error) {
	return []string{DemoProject, DemoStagingProject, DemoNoAccess, DemoOverQuota}, nil
}

// Query implements Source. The page token is the timestamp of the last
// entry returned; the next page continues with older entries.
func (d *Demo) Query(ctx context.Context, req Request) (Page, error) {
	select {
	case <-time.After(d.Latency):
	case <-ctx.Done():
		return Page{}, AsError(ctx.Err())
	}
	switch req.Project {
	case "":
		return Page{}, NoProjectError()
	case DemoNoAccess:
		return Page{}, Classify(`ERROR: (gcloud.logging.read) PERMISSION_DENIED: Permission 'logging.logEntries.list' denied on resource (or it may not exist).`)
	case DemoOverQuota:
		return Page{}, Classify(`ERROR: (gcloud.logging.read) RESOURCE_EXHAUSTED: Quota exceeded for quota metric 'Read requests' of service 'logging.googleapis.com'.`)
	}
	d.mu.Lock()
	p, ok := d.projects[req.Project]
	var entries []map[string]any
	if ok {
		p.extend(d.Now())
		entries = p.entries
	}
	d.mu.Unlock()
	if !ok {
		return Page{}, Classify(fmt.Sprintf("ERROR: (gcloud.logging.read) NOT_FOUND: project %q not found", req.Project))
	}
	expr, err := filterlang.Compile(req.Filter)
	if err != nil {
		return Page{}, invalidFilter("%v", err)
	}
	var before time.Time
	if req.PageToken != "" {
		if before, err = time.Parse(time.RFC3339Nano, req.PageToken); err != nil {
			return Page{}, &Error{Kind: KindUnknown, Title: "Bad page token", Detail: err.Error()}
		}
	}
	size := req.PageSize
	if size <= 0 {
		size = 100
	}
	page := Page{}
	for _, m := range entries {
		if !before.IsZero() && !entryTime(m).Before(before) {
			continue
		}
		if !expr.Match(m) {
			continue
		}
		if len(page.Entries) == size {
			last := page.Entries[size-1].Timestamp
			page.NextPageToken = last.UTC().Format(time.RFC3339Nano)
			break
		}
		page.Entries = append(page.Entries, EntryFromMap(m))
	}
	return page, nil
}

func entryTime(m map[string]any) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, str(m["timestamp"]))
	return t
}

func newDemoProject(name string, now time.Time, n int, seed uint64) *demoProject {
	p := &demoProject{name: name, r: rand.New(rand.NewPCG(seed, 42)), services: demoServices(name), newest: now.Add(-2 * time.Second)}
	// Gaps grow with age: seconds apart in the last hour, minutes later, so
	// the default "last 1h" range has plenty to show.
	t := p.newest
	for i := 0; i < n; i++ {
		p.entries = append(p.entries, p.entry(t))
		gap := time.Duration(p.r.IntN(20)+1) * time.Second
		if now.Sub(t) > time.Hour {
			gap = time.Duration(p.r.IntN(240)+30) * time.Second
		}
		t = t.Add(-gap - time.Duration(p.r.IntN(1000))*time.Millisecond)
	}
	return p
}

// extend adds live entries between the newest one and now.
func (p *demoProject) extend(now time.Time) {
	var fresh []map[string]any
	for t := p.newest.Add(time.Duration(p.r.IntN(4000)+1500) * time.Millisecond); t.Before(now); t = t.Add(time.Duration(p.r.IntN(4000)+1500) * time.Millisecond) {
		fresh = append([]map[string]any{p.entry(t)}, fresh...)
		p.newest = t
	}
	if len(fresh) > 0 {
		p.entries = append(fresh, p.entries...)
	}
}

func (p *demoProject) entry(t time.Time) map[string]any {
	r := p.r
	total := 0
	for _, s := range p.services {
		total += s.weight
	}
	pick := r.IntN(total)
	var s service
	for _, c := range p.services {
		if pick < c.weight {
			s = c
			break
		}
		pick -= c.weight
	}
	e := map[string]any{
		"insertId":         fmt.Sprintf("%016x", r.Uint64())[:14],
		"timestamp":        t.UTC().Format(time.RFC3339Nano),
		"receiveTimestamp": t.Add(time.Duration(r.IntN(900)+50) * time.Millisecond).UTC().Format(time.RFC3339Nano),
		"logName":          fmt.Sprintf("projects/%s/logs/%s", p.name, s.logName),
		"resource":         s.resource(r),
		"severity":         "INFO",
	}
	if r.IntN(3) > 0 {
		e["trace"] = fmt.Sprintf("projects/%s/traces/%016x%016x", p.name, r.Uint64(), r.Uint64())
		e["spanId"] = fmt.Sprintf("%016x", r.Uint64())
	}
	s.gen(r, e)
	return e
}

type service struct {
	name     string
	resource func(r *rand.Rand) map[string]any
	logName  string
	weight   int
	gen      func(r *rand.Rand, e map[string]any)
}

func oneOf[T any](r *rand.Rand, xs ...T) T { return xs[r.IntN(len(xs))] }

func k8s(cluster, ns, container string) func(r *rand.Rand) map[string]any {
	return func(r *rand.Rand) map[string]any {
		return map[string]any{"type": "k8s_container", "labels": map[string]any{
			"project_id": "", "location": "europe-west1", "cluster_name": cluster,
			"namespace_name": ns, "container_name": container,
			"pod_name": fmt.Sprintf("%s-%x-%s", container, r.IntN(0xfffff), oneOf(r, "x7k2p", "m9q4d", "b2c8z")),
		}}
	}
}

func demoServices(project string) []service {
	withProject := func(f func(r *rand.Rand) map[string]any) func(r *rand.Rand) map[string]any {
		return func(r *rand.Rand) map[string]any {
			m := f(r)
			if l, ok := m["labels"].(map[string]any); ok {
				l["project_id"] = project
			}
			return m
		}
	}
	return []service{
		{name: "api-gateway", weight: 30, logName: "stdout", resource: withProject(k8s("prod-eu", "shop", "api-gateway")), gen: genAccessLog},
		{name: "checkout", weight: 18, logName: "stdout", resource: withProject(k8s("prod-eu", "shop", "checkout")), gen: genCheckout},
		{name: "payments", weight: 10, logName: "stderr", resource: withProject(k8s("prod-eu", "shop", "payments")), gen: genPayments},
		{name: "frontend", weight: 15, logName: "run.googleapis.com%2Frequests", resource: withProject(func(r *rand.Rand) map[string]any {
			return map[string]any{"type": "cloud_run_revision", "labels": map[string]any{
				"project_id": "", "service_name": "frontend", "location": "europe-west1",
				"revision_name": oneOf(r, "frontend-00041-kav", "frontend-00042-wiz"),
			}}
		}), gen: genRunRequest},
		{name: "image-resizer", weight: 6, logName: "run.googleapis.com%2Fstderr", resource: withProject(func(r *rand.Rand) map[string]any {
			return map[string]any{"type": "cloud_run_revision", "labels": map[string]any{
				"project_id": "", "service_name": "image-resizer", "location": "europe-west1",
				"revision_name": "image-resizer-00007-pod",
			}}
		}), gen: genPython},
		{name: "db-proxy", weight: 6, logName: "syslog", resource: withProject(func(r *rand.Rand) map[string]any {
			return map[string]any{"type": "gce_instance", "labels": map[string]any{
				"project_id": "", "zone": "europe-west1-b", "instance_id": "4519920340182736511",
			}}
		}), gen: genSyslog},
		{name: "send-email", weight: 5, logName: "cloudfunctions.googleapis.com%2Fcloud-functions", resource: withProject(func(r *rand.Rand) map[string]any {
			return map[string]any{"type": "cloud_function", "labels": map[string]any{
				"project_id": "", "function_name": "send-email", "region": "europe-west1",
			}}
		}), gen: genFunction},
		{name: "audit", weight: 4, logName: "cloudaudit.googleapis.com%2Factivity", resource: withProject(func(r *rand.Rand) map[string]any {
			return map[string]any{"type": oneOf(r, "gcs_bucket", "gce_instance", "k8s_cluster"), "labels": map[string]any{"project_id": ""}}
		}), gen: genAudit},
		{name: "cloudsql", weight: 6, logName: "cloudsql.googleapis.com%2Fpostgres.log", resource: withProject(func(r *rand.Rand) map[string]any {
			return map[string]any{"type": "cloudsql_database", "labels": map[string]any{
				"project_id": "", "database_id": project + ":orders-db", "region": "europe-west1",
			}}
		}), gen: genPostgres},
	}
}

var paths = []string{"/api/v1/cart", "/api/v1/products", "/api/v1/products/8812", "/api/v1/orders", "/api/v1/checkout", "/healthz", "/api/v1/search?q=red+shoes&page=2"}

func httpRequest(r *rand.Rand, status int) map[string]any {
	return map[string]any{
		"requestMethod": oneOf(r, "GET", "GET", "GET", "POST", "PUT", "DELETE"),
		"requestUrl":    "https://shop.example.com" + oneOf(r, paths...),
		"status":        status,
		"latency":       fmt.Sprintf("%.3fs", float64(r.IntN(1800)+5)/1000),
		"remoteIp":      fmt.Sprintf("203.0.113.%d", r.IntN(250)+1),
		"userAgent":     oneOf(r, "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_2) AppleWebKit/605.1.15", "curl/8.4.0", "okhttp/4.12.0", "GoogleHC/1.0"),
		"responseSize":  strconv.Itoa(r.IntN(50000) + 120),
	}
}

func status(r *rand.Rand) int {
	switch n := r.IntN(100); {
	case n < 80:
		return 200
	case n < 86:
		return 304
	case n < 92:
		return 404
	case n < 96:
		return 429
	default:
		return oneOf(r, 500, 502, 503)
	}
}

func sevForStatus(code int) string {
	switch {
	case code >= 500:
		return "ERROR"
	case code >= 400:
		return "WARNING"
	}
	return "INFO"
}

func genAccessLog(r *rand.Rand, e map[string]any) {
	code := status(r)
	req := httpRequest(r, code)
	e["severity"] = sevForStatus(code)
	e["httpRequest"] = req
	e["labels"] = map[string]any{"k8s-pod/app": "api-gateway", "k8s-pod/version": oneOf(r, "v2.14.1", "v2.15.0"), "env": "prod"}
	e["jsonPayload"] = map[string]any{
		"message":    fmt.Sprintf("%s %s %d", req["requestMethod"], strings.TrimPrefix(req["requestUrl"].(string), "https://shop.example.com"), code),
		"latency_ms": r.IntN(1800) + 5,
		"user_id":    fmt.Sprintf("u_%06d", r.IntN(999999)),
		"upstream":   oneOf(r, "checkout:8080", "catalog:8080", "search:9200"),
	}
}

func genCheckout(r *rand.Rand, e map[string]any) {
	e["labels"] = map[string]any{"k8s-pod/app": "checkout", "k8s-pod/version": "v1.9.3", "env": "prod"}
	order := fmt.Sprintf("ord_%08d", r.IntN(99999999))
	switch n := r.IntN(20); {
	case n < 12:
		e["jsonPayload"] = map[string]any{"message": "order placed", "order_id": order,
			"items": r.IntN(6) + 1, "total": map[string]any{"amount": float64(r.IntN(40000))/100 + 4.99, "currency": "EUR"},
			"customer": map[string]any{"id": fmt.Sprintf("c_%05d", r.IntN(99999)), "tier": oneOf(r, "free", "plus", "pro")}}
	case n < 16:
		e["severity"] = "DEBUG"
		e["jsonPayload"] = map[string]any{"message": "cart recalculated", "order_id": order, "discounts": []any{"WINTER10", "FREESHIP"}, "cache_hit": r.IntN(2) == 0}
	case n < 18:
		e["severity"] = "WARNING"
		e["jsonPayload"] = map[string]any{"message": "inventory reservation slow, retrying", "order_id": order, "attempt": r.IntN(3) + 2, "elapsed_ms": r.IntN(4000) + 1500}
	default:
		e["severity"] = "ERROR"
		e["jsonPayload"] = map[string]any{
			"message":  "failed to place order: rpc error: code = Unavailable desc = connection refused to payments.shop.svc.cluster.local:443 after 3 attempts; giving up and returning 503 to the client so the frontend can show the retry banner",
			"order_id": order, "error": map[string]any{"code": 14, "type": "UNAVAILABLE", "retryable": true},
		}
		e["sourceLocation"] = map[string]any{"file": "internal/checkout/service.go", "line": "214", "function": "checkout.(*Service).PlaceOrder"}
	}
}

const goPanic = `panic: runtime error: invalid memory address or nil pointer dereference
[signal SIGSEGV: segmentation violation code=0x1 addr=0x18 pc=0x8a4b2f]

goroutine 4127 [running]:
github.com/example/shop/payments/internal/stripe.(*Client).Capture(0x0, {0xc0004a2000, 0x1c})
	/src/payments/internal/stripe/client.go:118 +0x2f
github.com/example/shop/payments/internal/api.(*Handler).capture(0xc000126a80, {0xb31d40, 0xc0002e61c0}, 0xc00038e100)
	/src/payments/internal/api/handler.go:77 +0x1d4
net/http.HandlerFunc.ServeHTTP(...)
	/usr/local/go/src/net/http/server.go:2166
net/http.(*conn).serve(0xc0001b4000, {0xb33b98, 0xc00009a3c0})
	/usr/local/go/src/net/http/server.go:2097 +0x5c8`

func genPayments(r *rand.Rand, e map[string]any) {
	e["labels"] = map[string]any{"k8s-pod/app": "payments", "env": "prod"}
	switch n := r.IntN(10); {
	case n < 6:
		e["textPayload"] = fmt.Sprintf("capture ok intent=pi_%x amount=%d currency=eur", r.Uint32(), r.IntN(50000))
	case n < 8:
		e["severity"] = "WARNING"
		e["textPayload"] = fmt.Sprintf("stripe webhook signature mismatch, ignoring event evt_%x", r.Uint32())
	case n < 9:
		e["severity"] = "CRITICAL"
		e["textPayload"] = goPanic
	default:
		e["severity"] = "ERROR"
		e["textPayload"] = fmt.Sprintf("capture failed intent=pi_%x: card_declined (insufficient_funds)", r.Uint32())
	}
}

func genRunRequest(r *rand.Rand, e map[string]any) {
	code := status(r)
	e["severity"] = sevForStatus(code)
	e["httpRequest"] = httpRequest(r, code)
	e["labels"] = map[string]any{"instanceId": fmt.Sprintf("00f46b9285%x", r.Uint32())}
}

const pyTrace = `Traceback (most recent call last):
  File "/app/main.py", line 52, in resize
    img = Image.open(io.BytesIO(blob.download_as_bytes()))
  File "/usr/local/lib/python3.12/site-packages/PIL/Image.py", line 3339, in open
    raise UnidentifiedImageError(msg)
PIL.UnidentifiedImageError: cannot identify image file <_io.BytesIO object at 0x7f3c2a1b9e50>`

func genPython(r *rand.Rand, e map[string]any) {
	if r.IntN(4) == 0 {
		e["severity"] = "ERROR"
		e["textPayload"] = pyTrace
		return
	}
	e["textPayload"] = fmt.Sprintf("resized gs://shop-images/products/%d.jpg to 3 variants in %dms", r.IntN(9000), r.IntN(900)+40)
}

func genSyslog(r *rand.Rand, e map[string]any) {
	msgs := []string{
		"cloud-sql-proxy[812]: New connection for \"demo:europe-west1:orders-db\"",
		"cloud-sql-proxy[812]: Client closed local connection on 127.0.0.1:5432",
		"kernel: [884213.112] TCP: request_sock_TCP: Possible SYN flooding on port 5432. Sending cookies.",
		"systemd[1]: Started Daily apt download activities.",
	}
	i := r.IntN(len(msgs))
	if i == 2 {
		e["severity"] = "WARNING"
	} else {
		e["severity"] = oneOf(r, "INFO", "DEFAULT", "NOTICE")
	}
	e["textPayload"] = msgs[i]
}

func genFunction(r *rand.Rand, e map[string]any) {
	e["labels"] = map[string]any{"execution_id": fmt.Sprintf("%x", r.Uint32())}
	if r.IntN(6) == 0 {
		e["severity"] = "ERROR"
		e["textPayload"] = "Function execution took 60002 ms, finished with status: 'timeout'"
		return
	}
	e["textPayload"] = fmt.Sprintf("Sent order confirmation to customer c_%05d via sendgrid (message id %x)", r.IntN(99999), r.Uint32())
}

var auditEvents = []struct{ service, method, resource, resType string }{
	{"storage.googleapis.com", "storage.buckets.update", "projects/_/buckets/shop-images", "gcs_bucket"},
	{"compute.googleapis.com", "v1.compute.instances.stop", "projects/demo/zones/europe-west1-b/instances/db-proxy-1", "gce_instance"},
	{"k8s.io", "io.k8s.apps.v1.deployments.patch", "apps/v1/namespaces/shop/deployments/checkout", "k8s_cluster"},
	{"cloudresourcemanager.googleapis.com", "SetIamPolicy", "projects/demo", "project"},
}

func genAudit(r *rand.Rand, e map[string]any) {
	ev := auditEvents[r.IntN(len(auditEvents))]
	e["severity"] = "NOTICE"
	e["resource"].(map[string]any)["type"] = ev.resType
	e["protoPayload"] = map[string]any{
		"@type":              "type.googleapis.com/google.cloud.audit.AuditLog",
		"methodName":         ev.method,
		"serviceName":        ev.service,
		"resourceName":       ev.resource,
		"authenticationInfo": map[string]any{"principalEmail": oneOf(r, "alice@example.com", "deploy-bot@demo.iam.gserviceaccount.com")},
		"requestMetadata":    map[string]any{"callerIp": "198.51.100.7", "callerSuppliedUserAgent": "google-cloud-sdk gcloud/502.0.0"},
		"status":             map[string]any{},
	}
}

func genPostgres(r *rand.Rand, e map[string]any) {
	switch n := r.IntN(10); {
	case n < 6:
		e["textPayload"] = fmt.Sprintf("%s UTC [%d]: [1-1] db=orders,user=checkout LOG:  duration: %d.%03d ms  statement: SELECT o.id, o.status, o.total FROM orders o WHERE o.customer_id = $1 ORDER BY o.created_at DESC LIMIT 20",
			entryTime(e).Format("2006-01-02 15:04:05.000"), r.IntN(90000)+1000, r.IntN(3000), r.IntN(1000))
	case n < 9:
		e["textPayload"] = "checkpoint complete: wrote 1832 buffers (11.2%); 0 WAL file(s) added, 0 removed, 3 recycled"
	default:
		e["severity"] = "ERROR"
		e["textPayload"] = "ERROR:  duplicate key value violates unique constraint \"orders_idempotency_key_key\"\nDETAIL:  Key (idempotency_key)=(c1f3b8e0-2b7c-4a41-9a51-77d0f0a3e2c4) already exists.\nSTATEMENT:  INSERT INTO orders (idempotency_key, customer_id, total) VALUES ($1, $2, $3)"
	}
}
