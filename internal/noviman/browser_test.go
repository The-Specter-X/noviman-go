package noviman

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestBrowserWalkthrough uses the installed ChromeDriver when requested by CI.
func TestBrowserWalkthrough(t *testing.T) {
	driver := os.Getenv("NOVIMAN_CHROMEDRIVER")
	if driver == "" {
		t.Skip("set NOVIMAN_CHROMEDRIVER to run the browser walkthrough")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	s := testStore(t)
	var e error
	if e = s.Migrate(ctx); e != nil {
		t.Fatal(e)
	}
	if e = s.SeedDemo(ctx); e != nil {
		t.Fatal(e)
	}
	site := httptest.NewServer(NewServer(s))
	defer site.Close()
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	cmd := exec.CommandContext(ctx, driver, fmt.Sprintf("--port=%d", port), "--allowed-ips=127.0.0.1")
	cmd.Stderr = os.Stderr
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	endpoint := fmt.Sprintf("http://127.0.0.1:%d", port)
	client := &http.Client{Timeout: 15 * time.Second}
	ready := false
	for range 100 {
		r, e := client.Get(endpoint + "/status")
		if e == nil {
			r.Body.Close()
			if r.StatusCode == 200 {
				ready = true
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		t.Fatal("ChromeDriver did not start")
	}
	request := func(method, path string, body Row) any {
		t.Helper()
		var src io.Reader
		if body != nil {
			src = bytes.NewBufferString(jsonString(body))
		}
		req, e := http.NewRequestWithContext(ctx, method, endpoint+path, src)
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("Content-Type", "application/json")
		res, e := client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		var out Row
		if e = json.NewDecoder(res.Body).Decode(&out); e != nil {
			t.Fatal(e)
		}
		if res.StatusCode >= 400 {
			t.Fatalf("WebDriver %s: %v", path, out)
		}
		return out["value"]
	}
	options := Row{"args": []string{"--headless=new", "--no-sandbox", "--disable-dev-shm-usage"}, "mobileEmulation": Row{"deviceMetrics": Row{"width": 390, "height": 844, "pixelRatio": 1}}}
	session := request("POST", "/session", Row{"capabilities": Row{"alwaysMatch": Row{"browserName": "chrome", "goog:chromeOptions": options}}}).(map[string]any)
	sid := "/session/" + str(session["sessionId"])
	defer request("DELETE", sid, nil)
	goTo := func(p string) { t.Helper(); request("POST", sid+"/url", Row{"url": site.URL + p}) }
	js := func(script string) any {
		t.Helper()
		return request("POST", sid+"/execute/sync", Row{"script": script, "args": []any{}})
	}
	expect := func(script string) {
		t.Helper()
		for range 50 {
			if js(script) == true {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("browser assertion failed: %s", script)
	}
	goTo("/")
	expect("return document.querySelectorAll('.book').length===20")
	expect("return document.querySelectorAll('.spotlight').length===1 && document.querySelectorAll('#popular li').length>0")
	expect("return document.documentElement.scrollWidth<=innerWidth+1")
	js("document.querySelector('.book a').click()")
	expect("return location.pathname==='/novels/city-of-last-stars'")
	goTo("/login")
	js("document.querySelector('[name=login]').value='reader';document.querySelector('[name=password]').value='Noviman-demo-2026!';document.querySelector('form').requestSubmit()")
	expect("return location.pathname==='/' && !!document.querySelector('a[href=\"/account\"]')")
	goTo("/novels/city-of-last-stars/chapter/4?group=1")
	expect("return document.querySelector('#prose')?.textContent.trim().length>50")
	expect("return document.querySelector('#progress')?.value>0 && !document.querySelector('#discussion')")
	js("let select=document.querySelector('#theme');select.value='sepia';select.dispatchEvent(new Event('change'))")
	expect("return document.querySelector('#reader').dataset.theme==='sepia'")
	goTo("/novels/city-of-last-stars/chapter/4?group=2")
	expect("return !document.querySelector('#prose, #discussion') && !!document.querySelector('form[action$=\"/unlock\"]')")
	goTo("/wallet")
	expect("return document.body.textContent.includes('120 سکه')")
	expect("return document.documentElement.scrollWidth<=innerWidth+1")
}
