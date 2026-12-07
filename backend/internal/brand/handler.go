// Package brand serves a client's look to the page: a script that applies it before anything is
// painted, its logo, and what a browser needs to install the app under the client's name and icon.
package brand

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/i18n"
)

// apply is shared with the app, which calls it again once it knows who signed in. It writes each
// mode's colours under that mode's selector, and the tab shows the brand's favicon, else its app
// icon, never the wide logo. Nulls fall back to the default look. Without a brand, Eigenpost's own
// colours apply the same way (own), so the stylesheet stays neutral and a client's brand that sets
// only some colours never inherits Eigenpost's. Muted text and borders stand aside while high contrast
// is on, so its stronger values show under any brand. A file rather than inline because the page's
// policy allows only scripts from Eigenpost.
const apply = `window.eigenpostApplyBrand=function(b){
var id='eigenpost-brand-style',s=document.getElementById(id);
if(s)s.remove();
var block=function(sel,o){var v='';for(var k in o)if(o[k])v+='--'+k+':'+o[k]+';';return v?sel+'{'+v+'}':''};
var mode=function(p,t,f){t=t||{};var h=t.highlight,tint=h&&'color-mix(in oklch,'+h+' 12%,transparent)';p=p||{};
return{brand:p.brand,'brand-foreground':p.foreground,'brand-text':p.text,background:t.background,card:t.card,popover:t.card,sidebar:t.sidebar,
secondary:t.muted,muted:t.muted,accent:t.muted,ring:h,'sidebar-accent':tint,'sidebar-accent-foreground':t.foreground,selection:tint,'selection-bar':h,
foreground:t.foreground,'card-foreground':t.foreground,'popover-foreground':t.foreground,'secondary-foreground':t.foreground,'accent-foreground':t.foreground,
'muted-foreground':t.mutedForeground,'sidebar-foreground':t.sidebarForeground,border:t.border,'sidebar-border':t.border,input:t.input,'logo-background':t.logoBackground||f}};
var hc={'muted-foreground':1,border:1,'sidebar-border':1,input:1}
var split=function(sel,o){var a={},c={}
for(var k in o)(hc[k]?c:a)[k]=o[k]
return block(sel,a)+block(sel+':not([data-contrast=high])',c)}
var own={light:{brand:'#1f3d34',foreground:'#ffffff'},
surfacesLight:{background:'#f7f5f0',card:'#fcfbf8',sidebar:'#efebe3',muted:'#ece8df',highlight:'#e4572e',foreground:'#18231f',mutedForeground:'#56615c',sidebarForeground:'#2a332f',border:'#e0dbd0',input:'#d9d3c7'},
surfaces:{background:'#141514',card:'#1b1d1c',sidebar:'#111211',muted:'#232625',highlight:'#ff6b42',foreground:'#eceae5',mutedForeground:'#9c9f9b',sidebarForeground:'#c9cbc7',border:'#2a2d2b',input:'#333634'}}
var c=b||own
var css=split(':root:not(.dark)',mode(c.light,c.surfacesLight))+split('.dark.dark',mode(c.dark,c.surfaces,(c.surfacesLight||{}).logoBackground))
+(b?block(':root:root',{radius:b.radius}):'');
if(css){s=document.createElement('style');s.id=id;s.textContent=css;document.head.appendChild(s)}
var icon=document.querySelector('link[rel="icon"]');
if(icon){var mark=b&&(b.faviconUrl||b.iconUrl);icon.type=mark?'':'image/svg+xml';icon.href=mark||'/favicon.svg'}
document.title=b?b.name:'Eigenpost';
window.eigenpostBrand=b};
`

// load shows the brand the last sign-in at this address stored, which is the person's own or
// their domain's and so more specific than the address's; without one, the address's brand. The
// browser keeps the stored brand per address, and the app changes it, never this script.
// Its storage key, imapio-brand, is a stored name kept from before the rename.
const load = `(function(){var b=null;
try{var k=localStorage.getItem('imapio-brand');if(k)b=JSON.parse(k)}catch(e){b=null}
if(b==null)b=window.eigenpostHostBrand;
window.eigenpostApplyBrand(b)})();
`

// language sets the page's language and direction before the app starts, so a right-to-left page
// paints that way from the first frame. The order is the person's choice in this device's copy of
// their preferences (unsaved changes over the saved ones), the address's language, the browser's,
// then English. It is called with the shipped codes (c) and the right-to-left ones (r), so the list
// of languages lives only in the locale files. The storage key imapio-preferences is a stored name
// kept from before the rename.
const language = `(function(c,r){var h=window.eigenpostHostLanguage,l,i,n=navigator,b=n.languages||[n.language];
function e(t){if(typeof t!='string')return null;t=t.toLowerCase();for(var i=0;i<c.length;i++)if(c[i].toLowerCase()==t)return c[i];return null}
function m(t){if(typeof t!='string')return null;t=t.replace(/_/g,'-').toLowerCase();var p=t.split('-')[0];if(e(t))return e(t);
if(p=='zh'){if(t!='zh'&&t!='zh-cn'&&t!='zh-sg'&&t.indexOf('zh-hans-')!=0)return null;p='zh-hans'}else if(p=='pt')p='pt-br';return e(p)}
try{var s=JSON.parse(localStorage.getItem('imapio-preferences')),q=s&&s.pending,o=s&&s.prefs;
l=e(q&&typeof q=='object'&&'language' in q?q.language:o&&o.language)}catch(x){l=null}
l=l||e(h);for(i=0;!l&&i<b.length;i++)l=m(b[i]);l=l||'en';
document.documentElement.lang=l;document.documentElement.dir=r.indexOf(l)<0?'ltr':'rtl'}`

// manifest is the web app manifest. The field names are the browser's.
type manifest struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	ShortName        string            `json:"short_name"`
	StartURL         string            `json:"start_url"`
	Scope            string            `json:"scope"`
	Display          string            `json:"display"`
	ThemeColor       string            `json:"theme_color"`
	BackgroundColor  string            `json:"background_color"`
	Icons            []manifestIcon    `json:"icons"`
	ProtocolHandlers []protocolHandler `json:"protocol_handlers"`
}

type manifestIcon struct {
	Src     string `json:"src"`
	Sizes   string `json:"sizes"`
	Type    string `json:"type"`
	Purpose string `json:"purpose"`
}

type protocolHandler struct {
	Protocol string `json:"protocol"`
	URL      string `json:"url"`
}

// eigenpostIcons are the frontend's own icons, used by an address without a brand icon.
var eigenpostIcons = []manifestIcon{
	{Src: "/icons/icon-192.png", Sizes: "192x192", Type: "image/png", Purpose: "any"},
	{Src: "/icons/icon-512.png", Sizes: "512x512", Type: "image/png", Purpose: "any"},
	{Src: "/icons/icon-maskable-512.png", Sizes: "512x512", Type: "image/png", Purpose: "maskable"},
}

// manifestFor is the manifest of an address with brand b, or Eigenpost's for nil.
func manifestFor(b *config.Brand) manifest {
	// Eigenpost's pine and paper, the light theme's accent and background.
	m := manifest{
		ID:               "/",
		Name:             "Eigenpost",
		StartURL:         "/mail",
		Scope:            "/",
		Display:          "standalone",
		ThemeColor:       "#1F3D34",
		BackgroundColor:  "#F7F5F0",
		Icons:            eigenpostIcons,
		ProtocolHandlers: []protocolHandler{{Protocol: "mailto", URL: "/compose?mailto=%s"}},
	}
	if b != nil {
		m.Name = b.Name
		if b.Light != nil {
			m.ThemeColor = b.Light.Brand
		}
		if url := b.IconURL(); url != "" {
			m.Icons = []manifestIcon{{Src: url, Sizes: "512x512", Type: "image/png", Purpose: "any"}}
		}
	}
	m.ShortName = m.Name
	return m
}

// Source is where the served brands come from: the operator file
// (*config.Config, in tests), or the Store, which the server uses. Before
// sign-in only the host is known, so these pages follow the host's brand.
type Source interface {
	BrandForHost(host string) *config.Brand
	BrandLogo(hash string) (data []byte, contentType string, ok bool)
	BrandIcon(hash string) ([]byte, bool)
	BrandFavicon(hash string) (data []byte, contentType string, ok bool)
}

// Handler serves GET /brand.js, GET /brand/logo/{hash}, GET /manifest.webmanifest, GET
// /brand/icon/{hash} and GET /apple-touch-icon.png. webDir is the built frontend, whose
// icons/apple-touch-icon.png an address without a brand icon gets; "" when there is none.
func Handler(cfg Source, webDir string) http.Handler {
	mux := http.NewServeMux()
	shipped := i18n.Shipped()
	rtl := []string{}
	for _, code := range shipped {
		if i18n.IsRTL(code) {
			rtl = append(rtl, code)
		}
	}
	codes, err := json.Marshal(shipped)
	if err != nil {
		panic(fmt.Sprintf("brand: language codes: %v", err))
	}
	rtlCodes, err := json.Marshal(rtl)
	if err != nil {
		panic(fmt.Sprintf("brand: right-to-left codes: %v", err))
	}
	// The codes are fixed for the life of the binary, so the script is built once.
	setLanguage := fmt.Sprintf("%s)(%s,%s);\n", language, codes, rtlCodes)
	mux.HandleFunc("GET /brand.js", func(w http.ResponseWriter, r *http.Request) {
		b := cfg.BrandForHost(r.Host)
		host, err := json.Marshal(b)
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		hostLanguage := "null"
		if b != nil && b.Language != "" {
			quoted, err := json.Marshal(b.Language)
			if err != nil {
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			hostLanguage = string(quoted)
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		// Not no-cache: a proxy that caches by file extension turns that into hours in the
		// browser, and a brand must change as soon as it is saved.
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprintf(w, "window.eigenpostHostLanguage=%s;\n%swindow.eigenpostHostBrand=%s;\n%s%s", hostLanguage, setLanguage, host, apply, load)
	})
	serveImage := func(w http.ResponseWriter, r *http.Request, data []byte, contentType string, ok bool) {
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		// An SVG opened directly is a document that could run scripts.
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if _, err := w.Write(data); err != nil {
			return
		}
	}
	mux.HandleFunc("GET /brand/logo/{hash}", func(w http.ResponseWriter, r *http.Request) {
		data, contentType, ok := cfg.BrandLogo(r.PathValue("hash"))
		serveImage(w, r, data, contentType, ok)
	})
	mux.HandleFunc("GET /brand/favicon/{hash}", func(w http.ResponseWriter, r *http.Request) {
		data, contentType, ok := cfg.BrandFavicon(r.PathValue("hash"))
		serveImage(w, r, data, contentType, ok)
	})
	mux.HandleFunc("GET /manifest.webmanifest", func(w http.ResponseWriter, r *http.Request) {
		body, err := json.Marshal(manifestFor(cfg.BrandForHost(r.Host)))
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/manifest+json")
		// Chosen by host like /brand.js, so a proxy must never keep one address's copy for another.
		w.Header().Set("Cache-Control", "no-store")
		if _, err := w.Write(body); err != nil {
			return
		}
	})
	mux.HandleFunc("GET /brand/icon/{hash}", func(w http.ResponseWriter, r *http.Request) {
		data, ok := cfg.BrandIcon(r.PathValue("hash"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		writeIcon(w, data, "public, max-age=31536000, immutable")
	})
	mux.HandleFunc("GET /apple-touch-icon.png", func(w http.ResponseWriter, r *http.Request) {
		// iOS asks for this one name on every address, so what it gets depends on the host and
		// mustn't be cached across them.
		if b := cfg.BrandForHost(r.Host); b != nil {
			if hash, ok := strings.CutPrefix(b.IconURL(), "/brand/icon/"); ok {
				if data, ok := cfg.BrandIcon(hash); ok {
					writeIcon(w, data, "no-store")
					return
				}
			}
		}
		if webDir == "" {
			http.NotFound(w, r)
			return
		}
		data, err := os.ReadFile(filepath.Join(webDir, "icons", "apple-touch-icon.png"))
		if errors.Is(err, fs.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		writeIcon(w, data, "no-store")
	})
	return mux
}

func writeIcon(w http.ResponseWriter, data []byte, cacheControl string) {
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if _, err := w.Write(data); err != nil {
		return
	}
}
