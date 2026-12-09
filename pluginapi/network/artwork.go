package network

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// SizedArtworkURL adds the rendering size without discarding an existing query.
func SizedArtworkURL(pic string, n int) string {
	if pic == "" || n <= 0 {
		return pic
	}
	if !strings.HasPrefix(pic, "http") {
		path, query, _ := strings.Cut(pic, "?")
		q, _ := url.ParseQuery(query)
		q.Set("size", strconv.Itoa(n))
		return path + "?" + q.Encode()
	}
	pic = strings.Replace(pic, "http://", "https://", 1)
	u, err := url.Parse(pic)
	if err != nil {
		return pic
	}
	q := u.Query()
	q.Set("param", fmt.Sprintf("%dy%d", n, n))
	u.RawQuery = q.Encode()
	return u.String()
}

// ArtworkRequestURL sizes NetEase thumbnails and leaves other HTTP URLs intact for the provider.
func ArtworkRequestURL(raw string, size int) string {
	u, err := url.Parse(raw)
	if err == nil && (u.Scheme == "http" || u.Scheme == "https") &&
		u.Hostname() != "music.126.net" && !strings.HasSuffix(u.Hostname(), ".music.126.net") {
		return raw
	}
	return SizedArtworkURL(raw, size)
}

// ArtworkCacheKey identifies a decoded variant even if the server URL is unchanged.
func ArtworkCacheKey(url string, size int) string {
	return url + "#" + strconv.Itoa(size)
}

// ArtworkSize reads the size attached to an opaque artwork reference.
func ArtworkSize(ref string, fallback int) int {
	_, raw, _ := strings.Cut(ref, "?")
	query, _ := url.ParseQuery(raw)
	if size, err := strconv.Atoi(query.Get("size")); err == nil && size > 0 {
		return size
	}
	return fallback
}
