package remote

import (
	bytes "bytes"
	context "context"
	errors "errors"
	io "io"
	http "net/http"
	net_url "net/url"
	regexp "regexp"
	strings "strings"
)

// The favicon a project's tile shows in place of its chosen icon. The
// portal fetches it itself, with no key, because the portal's pages only
// load images from the portal (img-src 'self').

const (
	// maxIconBytes is the largest icon kept; a bigger one is left out.
	maxIconBytes = 256 << 10
	// maxPageBytes is how much of the project's front page is read looking
	// for its <link rel="icon">.
	maxPageBytes = 256 << 10
)

// ErrNoIcon is a project that answered but serves no usable icon.
var ErrNoIcon = errors.New( "no icon found" )

// iconPaths are where apps usually keep their icon, tried in order after
// the front page's own <link rel="icon">. SVGs first: they stay sharp on a
// tile, and a CDN in front of an app tends to keep an old favicon.ico (an
// image with a long max-age) well after the app has a new one.
var iconPaths = []string{
	"/favicon.svg",
	"/icon.svg",
	"/static/favicon.svg",
	"/static/img/favicon.svg",
	"/favicon.ico",
	"/favicon.png",
	"/apple-touch-icon.png",
	"/static/favicon.ico",
	"/static/favicon.png",
	"/static/img/favicon.png",
	"/static/images/favicon.png",
	"/icon.png",
}

// iconClient follows a few redirects, but only on the project's own host:
// it carries no key, and an icon from somewhere else is not the project's.
var iconClient = &http.Client{
	Timeout: callTimeout,
	CheckRedirect: func( request *http.Request , via []*http.Request ) ( err error ) {
		if len( via ) >= 3 || request.URL.Host != via[ 0 ].URL.Host { err = http.ErrUseLastResponse }
		return
	},
}

var (
	linkTag   = regexp.MustCompile( `(?is)<link\b[^>]*>` )
	relAttr   = regexp.MustCompile( `(?is)\brel\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))` )
	hrefAttr  = regexp.MustCompile( `(?is)\bhref\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))` )
	typeAttr  = regexp.MustCompile( `(?is)\btype\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))` )
	svgOpener = regexp.MustCompile( `(?is)^\s*(?:<\?xml[^>]*>\s*)?(?:<!--.*?-->\s*)*(?:<!DOCTYPE[^>]*>\s*)?<svg\b` )
)

// Favicon is the icon the project at base_url serves: its bytes and their
// type (image/png, image/x-icon, image/svg+xml, image/gif, image/jpeg or
// image/webp). ErrNoIcon when it has none; any other error is not reaching
// it.
func Favicon( ctx context.Context , base_url string ) ( data []byte , content_type string , err error ) {
	base , err := net_url.Parse( base_url + "/" )
	if err != nil { return nil , "" , ErrNoIcon }
	candidates := pageIcons( ctx , base )
	for _ , path := range iconPaths {
		candidates = append( candidates , base.ResolveReference( &net_url.URL{ Path: strings.TrimPrefix( path , "/" ) } ).String() )
		// Also the host's root, for a project mounted under a path.
		candidates = append( candidates , base.ResolveReference( &net_url.URL{ Path: path } ).String() )
	}
	seen := map[string]bool{}
	reached := false
	for _ , candidate := range candidates {
		if seen[ candidate ] { continue }
		seen[ candidate ] = true
		data , content_type , reached_this , fetch_err := fetchIcon( ctx , candidate )
		if fetch_err == nil { return data , content_type , nil }
		reached = reached || reached_this
		if ctx.Err() != nil { break }
	}
	err = ErrNoIcon
	if reached == false { err = &Error{ Message: "could not reach the project for its icon" } }
	return nil , "" , err
}

// pageIcons are the icons the project's front page names, on its own host:
// SVG ones first (see iconPaths), then the rest in page order, then
// apple-touch-icon.
func pageIcons( ctx context.Context , base *net_url.URL ) ( found []string ) {
	request , err := http.NewRequestWithContext( ctx , http.MethodGet , base.String() , nil )
	if err != nil { return }
	request.Header.Set( "Accept" , "text/html" )
	response , err := iconClient.Do( request )
	if err != nil { return }
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 { return }
	page , _ := io.ReadAll( io.LimitReader( response.Body , maxPageBytes ) )
	page_url := response.Request.URL
	vector , touch := []string{} , []string{}
	for _ , tag := range linkTag.FindAll( page , -1 ) {
		rel := strings.ToLower( firstGroup( relAttr.FindSubmatch( tag ) ) )
		href := strings.TrimSpace( firstGroup( hrefAttr.FindSubmatch( tag ) ) )
		if href == "" || strings.Contains( " "+rel+" " , " icon " ) == false && strings.Contains( rel , "apple-touch-icon" ) == false { continue }
		target , parse_err := page_url.Parse( href )
		if parse_err != nil || target.Host != base.Host || ( target.Scheme != "http" && target.Scheme != "https" ) { continue }
		kind := strings.ToLower( firstGroup( typeAttr.FindSubmatch( tag ) ) )
		switch {
		case strings.Contains( rel , "apple-touch-icon" ):
			touch = append( touch , target.String() )
		case strings.Contains( kind , "svg" ) || strings.HasSuffix( strings.ToLower( target.Path ) , ".svg" ):
			vector = append( vector , target.String() )
		default:
			found = append( found , target.String() )
		}
	}
	found = append( append( vector , found... ) , touch... )
	return
}

func firstGroup( match [][]byte ) ( result string ) {
	for _ , group := range match[ min( 1 , len( match ) ): ] {
		if len( group ) > 0 { return string( group ) }
	}
	return
}

// fetchIcon fetches one candidate. reached is whether the project answered
// at all.
func fetchIcon( ctx context.Context , address string ) ( data []byte , content_type string , reached bool , err error ) {
	request , err := http.NewRequestWithContext( ctx , http.MethodGet , address , nil )
	if err != nil { return }
	request.Header.Set( "Accept" , "image/*" )
	response , err := iconClient.Do( request )
	if err != nil { return }
	defer response.Body.Close()
	reached = true
	if response.StatusCode != http.StatusOK { return nil , "" , reached , ErrNoIcon }
	data , err = io.ReadAll( io.LimitReader( response.Body , maxIconBytes + 1 ) )
	if err != nil || len( data ) == 0 || len( data ) > maxIconBytes { return nil , "" , reached , ErrNoIcon }
	content_type = IconType( data )
	if content_type == "" { return nil , "" , reached , ErrNoIcon }
	return
}

// IconType is what data is, by its bytes, when it is an image a tile may
// show; "" otherwise (an app's HTML 404 page served with status 200, say).
func IconType( data []byte ) ( content_type string ) {
	switch {
	case bytes.HasPrefix( data , []byte{ 0 , 0 , 1 , 0 } ):
		content_type = "image/x-icon"
	case svgOpener.Match( data[ :min( len( data ) , 4096 ) ] ):
		content_type = "image/svg+xml"
	default:
		switch sniffed := http.DetectContentType( data ); sniffed {
		case "image/png" , "image/gif" , "image/jpeg" , "image/webp" , "image/x-icon":
			content_type = sniffed
		}
	}
	return
}
