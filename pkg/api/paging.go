package api

// List calls read every page, so a list is whole in every output format.
// listPageSize is the rows asked for per request (the platform's lists take
// up to 200), and maxListPages stops a server that never ends its pages.
const (
	listPageSize = 100
	maxListPages = 200
)
