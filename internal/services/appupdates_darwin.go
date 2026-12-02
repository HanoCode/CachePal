//go:build darwin

package services

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/sysmaint/uninstall"
)

// ---- versions -----------------------------------------------------------------

func auCleanVersion(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if i := strings.IndexAny(s, "-+_,( "); i >= 0 {
		s = s[:i]
	}
	return s
}

func auVersionParts(s string) []int {
	if s == "" {
		return nil
	}
	fields := strings.Split(s, ".")
	parts := make([]int, 0, len(fields))
	for _, f := range fields {
		if f == "" || strings.Trim(f, "0123456789") != "" {
			return nil
		}
		n, err := strconv.Atoi(f)
		if err != nil || n < 0 {
			return nil
		}
		parts = append(parts, n)
	}
	return parts
}

func auCompareVersions(a, b []int) int {
	for i := 0; i < max(len(a), len(b)); i++ {
		x, y := 0, 0
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
	}
	return 0
}

func auUpdateState(current, latest string) (state, reason string) {
	c, l := auVersionParts(auCleanVersion(current)), auVersionParts(auCleanVersion(latest))
	if c == nil || l == nil {
		return "unknown", "uncomparable"
	}
	if auCompareVersions(l, c) > 0 {
		return "update", ""
	}
	return "current", ""
}

func auExtendsVersion(v, base []int) bool {
	return len(v) > len(base) && auCompareVersions(v[:len(base)], base) == 0
}

func auCaskState(short, build, cask string) (state, reason string) {
	s, l, b := auVersionParts(auCleanVersion(short)), auVersionParts(auCleanVersion(cask)), auVersionParts(auCleanVersion(build))
	_, caskBuild, _ := strings.Cut(strings.TrimSpace(cask), ",")
	caskBuild = strings.TrimSpace(caskBuild)
	extends := b != nil && auExtendsVersion(b, s)
	if s == nil || !auExtendsVersion(l, s) || (caskBuild == "" && !extends) {
		return auUpdateState(short, cask)
	}
	var against []int
	switch {
	case extends:
		against = l
	case b != nil && auCompareVersions(b, s) != 0:
		against = auVersionParts(auCleanVersion(caskBuild))
	}
	if against == nil {
		return auUpdateState(short, cask)
	}
	if auCompareVersions(against, b) > 0 {
		return "update", ""
	}
	return "current", ""
}

// ---- fetching feeds ------------------------------------------------------------

const (
	auFeedLimit     = 2 << 20
	auFeedTimeout   = 10 * time.Second
	auFeedRedirects = 5
)

var (
	auErrFeedURL      = errors.New("bad-url")
	auErrFeedRate     = errors.New("rate-limited")
	auErrFeedBad      = errors.New("bad-feed")
	auErrFeedNotFound = errors.New("not-found")
)

func auFeedURLOK(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host == "" {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.Contains(host, "%") {
		return false
	}
	for _, r := range host {
		if r > 127 {
			return false
		}
	}
	if ip := net.ParseIP(host); ip != nil {
		return !(ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() ||
			ip.IsLinkLocalMulticast() || ip.IsMulticast())
	}
	return true
}

var auFeedHTTP = &http.Client{
	Timeout: auFeedTimeout,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > auFeedRedirects || !auFeedURLOK(req.URL.String()) {
			return auErrFeedURL
		}
		return nil
	},
}

func auFetchFeed(ctx context.Context, raw string) ([]byte, error) {
	if !auFeedURLOK(raw) {
		return nil, auErrFeedURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSpace(raw), nil)
	if err != nil {
		return nil, auErrFeedURL
	}
	req.Header.Set("User-Agent", "CachePal")
	resp, err := auFeedHTTP.Do(req)
	if err != nil {
		if errors.Is(err, auErrFeedURL) {
			return nil, auErrFeedURL
		}
		return nil, err
	}
	defer resp.Body.Close()
	answered := req
	if resp.Request != nil {
		answered = resp.Request
	}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, auErrFeedNotFound
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, auErrFeedRate
	case resp.StatusCode == http.StatusForbidden && auGitHubHost(answered.URL):
		return nil, auErrFeedRate
	case resp.StatusCode == http.StatusForbidden:
		return nil, auErrFeedNotFound
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("%w: status %d", auErrFeedBad, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, auFeedLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > auFeedLimit {
		return nil, auErrFeedBad
	}
	return data, nil
}

func auGitHubHost(u *url.URL) bool {
	if u == nil {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	for _, d := range []string{"github.com", "githubusercontent.com"} {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

func auFeedReason(err error) string {
	switch {
	case errors.Is(err, auErrFeedURL):
		return "bad-url"
	case errors.Is(err, auErrFeedRate):
		return "rate-limited"
	case errors.Is(err, auErrFeedNotFound):
		return "not-found"
	case errors.Is(err, auErrFeedBad):
		return "bad-feed"
	default:
		return "network"
	}
}

// ---- parsers -------------------------------------------------------------------

func auParseYAMLScalars(data []byte) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" || line[0] == ' ' || line[0] == '\t' || line[0] == '-' || line[0] == '#' {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '\'' && v[len(v)-1] == '\'' || v[0] == '"' && v[len(v)-1] == '"') {
			v = v[1 : len(v)-1]
		}
		m[strings.TrimSpace(k)] = v
	}
	return m
}

type auAppcastEnclosure struct {
	Version string `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle version,attr"`
	Short   string `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle shortVersionString,attr"`
}

type auAppcastItem struct {
	Version   string               `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle version"`
	Short     string               `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle shortVersionString"`
	MinOS     string               `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle minimumSystemVersion"`
	Channel   string               `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle channel"`
	Notes     string               `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle releaseNotesLink"`
	FullNotes string               `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle fullReleaseNotesLink"`
	Enclosure []auAppcastEnclosure `xml:"enclosure"`
}

func auParseAppcast(data []byte, osVersion string) (version, short, notes string, ok bool) {
	var feed struct {
		Items []auAppcastItem `xml:"channel>item"`
	}
	if xml.Unmarshal(data, &feed) != nil {
		return "", "", "", false
	}
	osParts := auVersionParts(auCleanVersion(osVersion))
	var best []int
	for _, it := range feed.Items {
		if strings.TrimSpace(it.Channel) != "" {
			continue
		}
		if min := auVersionParts(auCleanVersion(it.MinOS)); min != nil && osParts != nil && auCompareVersions(min, osParts) > 0 {
			continue
		}
		v, s := strings.TrimSpace(it.Version), strings.TrimSpace(it.Short)
		for _, e := range it.Enclosure {
			if v == "" {
				v = strings.TrimSpace(e.Version)
			}
			if s == "" {
				s = strings.TrimSpace(e.Short)
			}
		}
		key := auVersionParts(auCleanVersion(v))
		if key == nil {
			key = auVersionParts(auCleanVersion(s))
		}
		if key == nil || (best != nil && auCompareVersions(key, best) <= 0) {
			continue
		}
		best, version, short, notes = key, v, s, ""
		n := strings.TrimSpace(it.Notes)
		if !auFeedURLOK(n) {
			n = strings.TrimSpace(it.FullNotes)
		}
		if auFeedURLOK(n) {
			notes = n
		}
	}
	if best == nil {
		return "", "", "", false
	}
	if short == "" {
		short = version
	}
	return version, short, notes, true
}

type auBrewCask struct {
	token, version string
	apps           []string
}

func auParseBrewCasks(data []byte) []auBrewCask {
	var info struct {
		Casks []struct {
			Token     string                       `json:"token"`
			Version   string                       `json:"version"`
			Artifacts []map[string]json.RawMessage `json:"artifacts"`
		} `json:"casks"`
	}
	if json.Unmarshal(data, &info) != nil {
		return nil
	}
	out := []auBrewCask{}
	for _, c := range info.Casks {
		bc := auBrewCask{token: c.Token, version: c.Version}
		for _, art := range c.Artifacts {
			raw, ok := art["app"]
			if !ok {
				continue
			}
			var parts []json.RawMessage
			if json.Unmarshal(raw, &parts) != nil {
				continue
			}
			for _, p := range parts {
				var name string
				var target struct {
					Target string `json:"target"`
				}
				switch {
				case json.Unmarshal(p, &name) == nil:
					bc.apps = append(bc.apps, filepath.Base(name))
				case json.Unmarshal(p, &target) == nil && target.Target != "" && len(bc.apps) > 0:
					bc.apps[len(bc.apps)-1] = filepath.Base(target.Target)
				}
			}
		}
		out = append(out, bc)
	}
	return out
}

func auCaskIndex(casks []auBrewCask) map[string]auBrewCask {
	m := map[string]auBrewCask{}
	for _, c := range casks {
		for _, a := range c.apps {
			m[strings.ToLower(a)] = c
		}
	}
	return m
}

func auParseITunesLookup(data []byte) (version string, trackID int64, notesURL string, ok bool) {
	var r struct {
		ResultCount int `json:"resultCount"`
		Results     []struct {
			TrackID      int64  `json:"trackId"`
			Version      string `json:"version"`
			TrackViewURL string `json:"trackViewUrl"`
		} `json:"results"`
	}
	if json.Unmarshal(data, &r) != nil || r.ResultCount == 0 || len(r.Results) == 0 || r.Results[0].Version == "" || r.Results[0].TrackID == 0 {
		return "", 0, "", false
	}
	first := r.Results[0]
	if auFeedURLOK(first.TrackViewURL) {
		notesURL = first.TrackViewURL
	}
	return first.Version, first.TrackID, notesURL, true
}

// ---- installed bundle ----------------------------------------------------------

type auAppBundle struct {
	id, path, bundleID string
	short, build       string
	feed               string
	name, exec         string
	mas                bool
	electron           map[string]string
}

// auPlistValues reads top-level string keys from an XML plist.
func auPlistValues(data []byte) map[string]string {
	m := map[string]string{}
	dec := xml.NewDecoder(bytes.NewReader(data))
	depth := 0
	key := ""
	for {
		tok, err := dec.Token()
		if err != nil {
			return m
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch name := t.Name.Local; {
			case name == "dict" || name == "array":
				depth++
				key = ""
			case depth != 1:
			case name == "key":
				_ = dec.DecodeElement(&key, &t)
			case (name == "string" || name == "date") && key != "":
				var v string
				if dec.DecodeElement(&v, &t) == nil {
					m[key] = v
				}
				key = ""
			default:
				key = ""
			}
		case xml.EndElement:
			if t.Name.Local == "dict" || t.Name.Local == "array" {
				depth--
			}
		}
	}
}

var auPlistCache = struct {
	sync.Mutex
	items map[string]struct {
		id     identity.FileIdentity
		values map[string]string
	}
}{items: map[string]struct {
	id     identity.FileIdentity
	values map[string]string
}{}}

func auReadAppBundle(ctx context.Context, path string) (auAppBundle, bool) {
	plistPath := filepath.Join(path, "Contents", "Info.plist")
	id := identity.Capture(plistPath)
	auPlistCache.Lock()
	cached, found := auPlistCache.items[plistPath]
	auPlistCache.Unlock()
	m := cached.values
	if !found || id.IsZero() || cached.id != id {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "xml1", "-o", "-", plistPath).Output()
		if err != nil || ctx.Err() != nil {
			return auAppBundle{}, false
		}
		m = auPlistValues(out)
		if live := identity.Capture(plistPath); live == id && !id.IsZero() {
			auPlistCache.Lock()
			if len(auPlistCache.items) >= 512 {
				clear(auPlistCache.items)
			}
			auPlistCache.items[plistPath] = struct {
				id     identity.FileIdentity
				values map[string]string
			}{id, m}
			auPlistCache.Unlock()
		}
	}
	var err error
	b := auAppBundle{id: path, path: path, bundleID: m["CFBundleIdentifier"], short: m["CFBundleShortVersionString"],
		build: m["CFBundleVersion"], feed: strings.TrimSpace(m["SUFeedURL"]), name: m["CFBundleName"], exec: m["CFBundleExecutable"]}
	if b.name == "" {
		b.name = m["CFBundleDisplayName"]
	}
	_, err = os.Stat(filepath.Join(path, "Contents", "_MASReceipt", "receipt"))
	b.mas = err == nil
	if data, err := os.ReadFile(filepath.Join(path, "Contents", "Resources", "app-update.yml")); err == nil && len(data) < 64<<10 {
		b.electron = auParseYAMLScalars(data)
	}
	return b, true
}

// ---- external sources ----------------------------------------------------------

type auSources struct {
	brew      func(context.Context) []auBrewCask
	fetch     func(context.Context, string) ([]byte, error)
	region    string
	osVersion string
}

var auUpgradeMu = make(chan struct{}, 1)

func auFindTool(name string) string {
	if name == "" || filepath.Base(name) != name {
		return ""
	}
	for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin"} {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return path
		}
	}
	if path, err := exec.LookPath(name); err == nil {
		return path
	}
	return ""
}

func auRunTool(ctx context.Context, tool string, args []string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, tool, args...).CombinedOutput()
	return string(out), err
}

func auInstalledCasks(ctx context.Context) []auBrewCask {
	tool := auFindTool("brew")
	if tool == "" {
		return nil
	}
	select {
	case auUpgradeMu <- struct{}{}:
		defer func() { <-auUpgradeMu }()
	case <-ctx.Done():
		return nil
	}
	out, err := auRunTool(ctx, tool, []string{"info", "--cask", "--installed", "--json=v2"}, time.Minute)
	if err != nil {
		return nil
	}
	if i := strings.IndexByte(out, '{'); i > 0 {
		out = out[i:]
	}
	return auParseBrewCasks([]byte(out))
}

func auStoreRegion() string {
	out, err := exec.Command("/usr/bin/defaults", "read", "-g", "AppleLocale").Output()
	if err == nil {
		loc := strings.TrimSpace(string(out))
		if i := strings.IndexAny(loc, "@"); i >= 0 {
			loc = loc[:i]
		}
		if _, region, ok := strings.Cut(loc, "_"); ok && len(region) == 2 {
			return strings.ToLower(region)
		}
	}
	return "us"
}

func auOSVersion() string {
	out, err := exec.Command("/usr/sbin/sysctl", "-n", "kern.osproductversion").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func auRealSources() auSources {
	return auSources{brew: auInstalledCasks, fetch: auFetchFeed, region: auStoreRegion(), osVersion: auOSVersion()}
}

// ---- one app -------------------------------------------------------------------

func auElectronFeed(y map[string]string) string {
	channel := y["channel"]
	if channel == "" || strings.ContainsAny(channel, "/?#") {
		channel = "latest"
	}
	switch y["provider"] {
	case "github":
		if !auFileName(y["owner"]) || !auFileName(y["repo"]) {
			return ""
		}
		return "https://github.com/" + url.PathEscape(y["owner"]) + "/" + url.PathEscape(y["repo"]) + "/releases/latest/download/" + channel + "-mac.yml"
	case "generic":
		base := strings.TrimSpace(y["url"])
		if !auFeedURLOK(base) {
			return ""
		}
		if !strings.HasSuffix(base, "/") {
			base += "/"
		}
		return base + channel + "-mac.yml"
	}
	return ""
}

func auFileName(s string) bool {
	return s != "" && !strings.ContainsAny(s, `/\:?#`) && s != "." && s != ".."
}

func auElectronFeedNames(data []byte) []string {
	var names []string
	add := func(v string) {
		v = strings.Trim(strings.TrimSpace(v), `'"`)
		if v != "" && v != ">-" && v != "|" {
			if i := strings.LastIndexByte(v, '/'); i >= 0 {
				v = v[i+1:]
			}
			names = append(names, v)
		}
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r", ""), "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		var v string
		switch {
		case strings.HasPrefix(line, "path:"):
			v = strings.TrimSpace(strings.TrimPrefix(line, "path:"))
		case strings.HasPrefix(trimmed, "- url:") && line != trimmed:
			v = strings.TrimSpace(strings.TrimPrefix(trimmed, "- url:"))
		default:
			continue
		}
		if (v == ">-" || v == "|" || v == ">") && i+1 < len(lines) {
			v = lines[i+1]
		}
		add(v)
	}
	return names
}

func auFeedMatchesApp(names []string, b auAppBundle) bool {
	if len(names) == 0 {
		return true
	}
	norm := func(s string) string {
		var out strings.Builder
		for _, r := range strings.ToLower(s) {
			if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 127 && unicode.IsLetter(r) {
				out.WriteRune(r)
			}
		}
		return out.String()
	}
	var want []string
	for _, c := range []string{b.name, b.exec, strings.TrimSuffix(filepath.Base(b.path), ".app")} {
		if n := norm(c); n != "" {
			want = append(want, n)
		}
	}
	for _, name := range names {
		n := norm(name)
		for _, w := range want {
			if strings.Contains(n, w) {
				return true
			}
		}
	}
	return false
}

func auUnique(xs ...string) []string {
	var out []string
	for _, x := range xs {
		if x != "" && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

func auCheckTarget(ctx context.Context, b auAppBundle, src auSources, casks map[string]auBrewCask) (AppUpdateDTO, appUpdateAction) {
	u := AppUpdateDTO{ID: b.id, Current: b.short}
	fail := func(err error) (AppUpdateDTO, appUpdateAction) {
		u.State, u.Reason = "error", auFeedReason(err)
		if u.Reason == "bad-url" {
			u.State = "unknown"
		}
		return u, appUpdateAction{}
	}
	settle := func(current, latest string, a appUpdateAction) (AppUpdateDTO, appUpdateAction) {
		u.State, u.Reason = auUpdateState(current, latest)
		if u.State == "update" {
			u.Action = a.kind
			return u, a
		}
		return u, appUpdateAction{}
	}
	switch {
	case b.mas:
		u.Source = "mas"
		if b.bundleID == "" {
			u.State, u.Reason = "unknown", "no-source"
			return u, appUpdateAction{}
		}
		var (
			version, notes string
			id             int64
			ok             bool
		)
		for _, region := range auUnique(src.region, "us") {
			q := url.Values{"bundleId": {b.bundleID}, "entity": {"macSoftware"}, "country": {region}}
			data, err := src.fetch(ctx, "https://itunes.apple.com/lookup?"+q.Encode())
			if err != nil {
				return fail(err)
			}
			if version, id, notes, ok = auParseITunesLookup(data); ok {
				break
			}
		}
		if !ok {
			return fail(auErrFeedNotFound)
		}
		u.Latest, u.NotesURL = version, notes
		return settle(b.short, version, appUpdateAction{kind: "open-store", path: b.path, url: fmt.Sprintf("macappstore://apps.apple.com/app/id%d", id)})
	case casks[strings.ToLower(filepath.Base(b.path))].token != "":
		c := casks[strings.ToLower(filepath.Base(b.path))]
		u.Source, u.Latest = "brew", auCleanVersion(c.version)
		if u.State, u.Reason = auCaskState(b.short, b.build, c.version); u.State != "update" {
			return u, appUpdateAction{}
		}
		u.Action = "brew"
		return u, appUpdateAction{kind: "brew", token: c.token, path: b.path, latest: c.version}
	case b.feed != "":
		u.Source = "sparkle"
		if !auFeedURLOK(b.feed) {
			return fail(auErrFeedURL)
		}
		data, err := src.fetch(ctx, b.feed)
		if err != nil {
			return fail(err)
		}
		version, short, notes, ok := auParseAppcast(data, src.osVersion)
		if !ok {
			return fail(auErrFeedBad)
		}
		u.Latest, u.NotesURL = short, notes
		a := appUpdateAction{kind: "open-app", path: b.path}
		if auVersionParts(auCleanVersion(version)) != nil && auVersionParts(auCleanVersion(b.build)) != nil {
			return settle(b.build, version, a)
		}
		return settle(b.short, short, a)
	case b.electron != nil:
		u.Source = "electron"
		feed := auElectronFeed(b.electron)
		if feed == "" {
			u.Source, u.State, u.Reason = "", "unknown", "no-source"
			if p := b.electron["provider"]; p == "github" || p == "generic" {
				u.Source, u.Reason = "electron", "bad-url"
			}
			return u, appUpdateAction{}
		}
		data, err := src.fetch(ctx, feed)
		if err != nil {
			return fail(err)
		}
		latest := auParseYAMLScalars(data)["version"]
		if latest == "" {
			return fail(auErrFeedBad)
		}
		if !auFeedMatchesApp(auElectronFeedNames(data), b) {
			u.State, u.Reason = "unknown", "bad-feed"
			return u, appUpdateAction{}
		}
		u.Latest = latest
		return settle(b.short, latest, appUpdateAction{kind: "open-app", path: b.path})
	}
	u.State, u.Reason = "unknown", "no-source"
	return u, appUpdateAction{}
}

// ---- completed actions ---------------------------------------------------------

type auPendingAction struct {
	id         string
	generation uint64
	action     appUpdateAction
}

var auCache = struct {
	sync.Mutex
	m          map[string]appUpdateAction
	pending    map[uint64]*auPendingAction
	generation uint64
	next       uint64
}{m: map[string]appUpdateAction{}, pending: map[uint64]*auPendingAction{}}

func auBegin() uint64 {
	auCache.Lock()
	defer auCache.Unlock()
	auCache.generation++
	return auCache.generation
}

func auPublish(ctx context.Context, generation uint64, u AppUpdateDTO, a appUpdateAction, send func(AppUpdateDTO) error) error {
	auCache.Lock()
	if err := ctx.Err(); err != nil {
		auCache.Unlock()
		return err
	}
	if generation != auCache.generation {
		auCache.Unlock()
		return context.Canceled
	}
	var pending *auPendingAction
	if u.ID != "__done" {
		auCache.next++
		a.revision = auCache.next
		pending = &auPendingAction{id: u.ID, generation: generation, action: a}
		auCache.pending[a.revision] = pending
	}
	auCache.Unlock()
	err := send(u)
	if pending != nil {
		auCache.Lock()
		delete(auCache.pending, a.revision)
		if err == nil && generation == auCache.generation && a.revision > auCache.m[u.ID].revision {
			auCache.m[u.ID] = pending.action
		}
		auCache.Unlock()
	}
	return err
}

func auActionFor(id string) (appUpdateAction, bool) {
	auCache.Lock()
	defer auCache.Unlock()
	a := auCache.m[id]
	for _, pending := range auCache.pending {
		if pending.id == id && pending.generation == auCache.generation && pending.action.revision > a.revision {
			a = pending.action
		}
	}
	return a, a.kind != ""
}

func auForget(id string, revision uint64) {
	auCache.Lock()
	defer auCache.Unlock()
	a := auCache.m[id]
	if a.revision <= revision {
		auCache.m[id] = appUpdateAction{revision: revision}
	}
	if pending := auCache.pending[revision]; pending != nil && pending.id == id {
		pending.action = appUpdateAction{revision: revision}
	}
}

// ---- the whole list ------------------------------------------------------------

const auWorkers = 6

func auCheckAppUpdates(ctx context.Context, paths []string, send func(AppUpdateDTO) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	generation := auBegin()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	bundles := make([]auAppBundle, 0, len(paths))
	needBrew := false
	var sendMu sync.Mutex
	emit := func(u AppUpdateDTO, a appUpdateAction) error {
		sendMu.Lock()
		defer sendMu.Unlock()
		return auPublish(ctx, generation, u, a, send)
	}
	for _, id := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		b, ok := auReadAppBundle(ctx, id)
		if err := ctx.Err(); err != nil {
			return err
		}
		if !ok {
			if err := emit(AppUpdateDTO{ID: id, State: "unknown", Reason: "no-source"}, appUpdateAction{}); err != nil {
				return err
			}
			continue
		}
		bundles = append(bundles, b)
		needBrew = needBrew || !b.mas
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	src := auRealSources()
	fetch := src.fetch
	var feedsMu sync.Mutex
	feeds := map[string]func() ([]byte, error){}
	// 同一次检查共享完全相同 URL 的请求，不跨检查缓存版本信息。
	src.fetch = func(requestCtx context.Context, raw string) ([]byte, error) {
		feedsMu.Lock()
		load := feeds[raw]
		if load == nil {
			load = sync.OnceValues(func() ([]byte, error) { return fetch(requestCtx, raw) })
			if len(feeds) < 64 {
				feeds[raw] = load
			}
		}
		feedsMu.Unlock()
		return load()
	}
	var casks map[string]auBrewCask
	if needBrew && src.brew != nil {
		casks = auCaskIndex(src.brew(ctx))
	}
	jobs := make(chan auAppBundle)
	errs := make(chan error, 1)
	var wg sync.WaitGroup
	for range auWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for b := range jobs {
				if ctx.Err() != nil {
					return
				}
				u, a := auCheckTarget(ctx, b, src, casks)
				if ctx.Err() != nil {
					return
				}
				if err := emit(u, a); err != nil {
					select {
					case errs <- err:
					default:
					}
					cancel()
					return
				}
			}
		}()
	}
feed:
	for _, b := range bundles {
		select {
		case jobs <- b:
		case <-ctx.Done():
			break feed
		case err := <-errs:
			close(jobs)
			wg.Wait()
			return err
		}
	}
	close(jobs)
	wg.Wait()
	select {
	case err := <-errs:
		return err
	default:
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

// ---- upgrade -------------------------------------------------------------------

func auLastLine(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return ""
}

func auUpgrade(ctx context.Context, id string, _ appUpdateAction) AppUpgradeResultDTO {
	res := AppUpgradeResultDTO{ID: id}
	a, ok := auActionFor(id)
	if !ok {
		res.Code = "not-checked"
		return res
	}
	switch a.kind {
	case "open-store", "open-app":
		target := a.url
		if a.kind == "open-app" {
			target = a.path
		}
		openCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		out, err := exec.CommandContext(openCtx, "/usr/bin/open", target).CombinedOutput()
		cancel()
		if err != nil {
			res.Code, res.Detail = "open-failed", fmt.Sprintf("%v: %s", err, strings.TrimSpace(string(out)))
			return res
		}
		res.Done = true
		return res
	case "brew":
	default:
		res.Code = "not-checked"
		return res
	}
	select {
	case auUpgradeMu <- struct{}{}:
		defer func() { <-auUpgradeMu }()
	default:
		res.Code = "busy"
		return res
	}
	b, ok := auReadAppBundle(ctx, a.path)
	if !ok {
		res.Code = "not-checked"
		return res
	}
	// 运行中的应用不能被替换。
	running := uninstall.RunningBundleIDs()
	if running[strings.ToLower(b.bundleID)] {
		res.Code = "in-use"
		return res
	}
	tool := auFindTool("brew")
	if tool == "" {
		res.Code, res.Detail = "brew-failed", "no-tool"
		return res
	}
	res.Command = "brew upgrade --cask " + a.token
	out, err := auRunTool(context.WithoutCancel(ctx), tool, []string{"upgrade", "--cask", a.token}, 10*time.Minute)
	after, read := auReadAppBundle(context.WithoutCancel(ctx), a.path)
	res.Version = after.short
	changed := after.short != b.short || after.build != b.build
	if state, _ := auCaskState(after.short, after.build, a.latest); read && (state == "current" || err == nil && changed) {
		auForget(id, a.revision)
		res.Done, res.Command = true, ""
		return res
	}
	res.Code = "brew-failed"
	res.Detail = auLastLine(out)
	if res.Detail == "" && err != nil {
		res.Detail = err.Error()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		res.Detail = "timeout"
	}
	return res
}

func init() {
	appUpdateCheckFn = auCheckAppUpdates
	appUpdateUpgradeFn = auUpgrade
	appUpdateSupportFn = func() bool { return true }
}
