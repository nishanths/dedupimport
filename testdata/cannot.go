package a

import (
	"net/url"
	urlpkg "net/url"
)

var google = &url.URL{Host: "google.com"}

func fetch(url string) {
	x, err := urlpkg.Parse(url)
	// ...
}
