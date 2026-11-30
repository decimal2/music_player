package qqmusic

type CatalogKind string

const (
	CatalogSongs     CatalogKind = "songs"
	CatalogArtists   CatalogKind = "artists"
	CatalogPlaylists CatalogKind = "playlists"
	CatalogAlbums    CatalogKind = "albums"
	CatalogUsers     CatalogKind = "users"
)

// CatalogEntry identifies a browsable provider object across pages. Two
// objects with the same display name can have different IDs.
type CatalogEntry struct {
	Kind   CatalogKind
	ID     string
	Name   string
	Detail string
}

type CatalogPage struct {
	Kind    CatalogKind
	Name    string
	Entries []CatalogEntry
	Tracks  []Track
	More    bool
}
