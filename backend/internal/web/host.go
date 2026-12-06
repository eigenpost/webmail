package web

import "net/http"

// ByHost serves the admin app's page to requests for the admin host and the
// webmail's to every other host. Either may be nil: that app's pages then
// answer 404. The API is routed before this and answers on every host.
func ByHost(isAdminHost func(host string) bool, admin, webmail http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		site := webmail
		if isAdminHost != nil && isAdminHost(r.Host) {
			site = admin
		}
		if site == nil {
			http.NotFound(w, r)
			return
		}
		site.ServeHTTP(w, r)
	})
}
