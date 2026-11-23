// Package brand serves a client's look to the page: a script that applies it before anything is
// painted, and its logo.
package brand

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/imapio/imapio/backend/internal/config"
)

// apply is shared with the app, which calls it again once it knows who signed in. Nulls fall back
// to the default look. A file rather than inline because the page's policy allows only scripts
// from Imapio.
const apply = `window.imapioApplyBrand=function(b){
var id='imapio-brand-style',s=document.getElementById(id);
if(s)s.remove();
var block=function(sel,o){var v='';for(var k in o)if(o[k])v+='--'+k+':'+o[k]+';';return v?sel+'{'+v+'}':''};
var l=b&&b.light||{},d=b&&b.dark||{},t=b&&b.surfaces||{},h=t.highlight,tint=h&&'color-mix(in oklch,'+h+' 12%,transparent)';
var css=b?block(':root:not(.dark)',{brand:l.brand,'brand-foreground':l.foreground,'brand-text':l.text})
+block('.dark.dark',{brand:d.brand,'brand-foreground':d.foreground,'brand-text':d.text,background:t.background,card:t.card,popover:t.card,sidebar:t.sidebar,
secondary:t.muted,muted:t.muted,accent:t.muted,ring:h,'sidebar-accent':tint,'sidebar-accent-foreground':t.foreground,selection:tint,'selection-bar':h,
foreground:t.foreground,'card-foreground':t.foreground,'popover-foreground':t.foreground,'secondary-foreground':t.foreground,'accent-foreground':t.foreground,
'muted-foreground':t.mutedForeground,'sidebar-foreground':t.sidebarForeground,border:t.border,'sidebar-border':t.border,input:t.input})
+block(':root:root',{radius:b.radius}):'';
if(css){s=document.createElement('style');s.id=id;s.textContent=css;document.head.appendChild(s)}
var icon=document.querySelector('link[rel="icon"]');
if(icon){var logo=b&&b.logoUrl;icon.type=logo?'':'image/svg+xml';icon.href=logo||'/favicon.svg'}
document.title=b?b.name:'Imapio';
window.imapioBrand=b};
`

// load shows the address's own brand whenever it has one, whoever signed in. Only an address
// without one shows the brand its last sign-in stored, which the browser keeps per address.
const load = `(function(){var b=window.imapioHostBrand;
if(b==null)try{var k=localStorage.getItem('imapio-brand');if(k)b=JSON.parse(k)}catch(e){b=null}
window.imapioApplyBrand(b)})();
`

// Handler serves GET /brand.js and GET /brand/logo/{hash}.
func Handler(cfg *config.Config) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /brand.js", func(w http.ResponseWriter, r *http.Request) {
		host, err := json.Marshal(cfg.BrandForHost(r.Host))
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		// Not no-cache: a proxy that caches by file extension turns that into hours in the
		// browser, and a brand must change on restart.
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprintf(w, "window.imapioHostBrand=%s;\n%s%s", host, apply, load)
	})
	mux.HandleFunc("GET /brand/logo/{hash}", func(w http.ResponseWriter, r *http.Request) {
		data, contentType, ok := cfg.BrandLogo(r.PathValue("hash"))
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
	})
	return mux
}
