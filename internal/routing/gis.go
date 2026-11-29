package routing

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	// TECOLayer is City of Tampa TrafficManagementViewer layer 21, the TECO streetlight inventory.
	TECOLayer = "https://arcgis.tampagov.net/arcgis/rest/services/Transportation/TrafficManagementViewer/MapServer/21"
	// TECOQuery is that layer's query endpoint. Legacy_Grid_Number is the 6 or 10 digit id.
	TECOQuery = TECOLayer + "/query"
	// CityQuery is the City-maintained streetlight inventory.
	CityQuery = "https://arcgis.tampagov.net/arcgis/rest/services/Transportation/StreetLightsCOT/FeatureServer/0/query"
	// RoadQuery is the Hillsborough roadway layer. authrty is H, S, C, or X.
	RoadQuery = "https://gisdextweb1.hillsboroughcounty.org/arcgis/rest/services/Hosted/Roads_and_Transportation/FeatureServer/1/query"
	// LimitsQuery is the City of Tampa boundary.
	LimitsQuery = "https://arcgis.tampagov.net/arcgis/rest/services/AdministrativeArea/TampaBoundary/FeatureServer/0/query"
	// FDOTQuery is FDOT RCI layer 15, state roads. The server rejects non-browser user agents.
	FDOTQuery = "https://gis.fdot.gov/arcgis/rest/services/RCI_Layers/FeatureServer/15/query"
	// ZIPQuery is the Census TIGERweb ZIP Code Tabulation Area layer. A ZCTA matches the
	// postal ZIP for nearly every street address and is close enough for a form's ZIP box.
	ZIPQuery = "https://tigerweb.geo.census.gov/arcgis/rest/services/TIGERweb/PUMA_TAD_TAZ_UGA_ZCTA/MapServer/1/query"

	browserUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

// Client queries the public ArcGIS layers.
type Client struct {
	HTTP            *http.Client
	TECO            string
	City            string
	Roads           string
	Limits          string
	FDOT            string
	ZIP             string
	InventoryRadius float64
	RoadRadius      float64
	UserAgent       string
}

// NewClient returns a client pointed at the live layers.
func NewClient(inventoryRadius, roadRadius float64) *Client {
	if inventoryRadius <= 0 {
		inventoryRadius = InventoryRadiusM
	}
	if roadRadius <= 0 {
		roadRadius = RoadRadiusM
	}
	return &Client{
		HTTP:            &http.Client{Timeout: 20 * time.Second},
		TECO:            TECOQuery,
		City:            CityQuery,
		Roads:           RoadQuery,
		Limits:          LimitsQuery,
		FDOT:            FDOTQuery,
		ZIP:             ZIPQuery,
		InventoryRadius: inventoryRadius,
		RoadRadius:      roadRadius,
		UserAgent:       browserUA,
	}
}

// layerTimeout bounds each layer so one slow server becomes a routing note
// instead of holding the reporter's submit for the whole request budget.
var layerTimeout = 8 * time.Second

// Locate gathers evidence and decides. A single failed layer is recorded as a note.
func (c *Client) Locate(ctx context.Context, lon, lat float64, poleTag string) (Decision, error) {
	if c.InventoryRadius <= 0 {
		c.InventoryRadius = InventoryRadiusM
	}
	if c.RoadRadius <= 0 {
		c.RoadRadius = RoadRadiusM
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	tag := NormalizeTag(poleTag)
	var (
		mu sync.Mutex
		ev Evidence
	)
	note := func(format string, args ...any) {
		mu.Lock()
		ev.Notes = append(ev.Notes, fmt.Sprintf(format, args...))
		mu.Unlock()
	}
	var wg sync.WaitGroup
	run := func(name string, fn func(ctx context.Context) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			lctx, lcancel := context.WithTimeout(ctx, layerTimeout)
			defer lcancel()
			if err := fn(lctx); err != nil {
				note("%s: %s", name, err.Error())
			}
		}()
	}

	if IsTECOGrid(tag) {
		run("TECO grid lookup", func(ctx context.Context) error {
			hits, err := c.lights(ctx, c.TECO, "Legacy_Grid_Number = "+tag, "", true)
			for i := range hits {
				hits[i].Exact = true
			}
			mu.Lock()
			ev.TECO = append(ev.TECO, hits...)
			mu.Unlock()
			return err
		})
	} else if tag != "" {
		// A City-style tag is never sent to the TECO layer.
		where := "POLEID = '" + strings.ReplaceAll(tag, "'", "''") + "'"
		run("City pole lookup", func(ctx context.Context) error {
			hits, err := c.lights(ctx, c.City, where, "", false)
			for i := range hits {
				hits[i].Exact = true
			}
			mu.Lock()
			ev.City = append(ev.City, hits...)
			mu.Unlock()
			return err
		})
	}

	run("TECO nearby", func(ctx context.Context) error {
		hits, err := c.lights(ctx, c.TECO, "", pointGeom(lon, lat), true)
		mu.Lock()
		ev.TECO = append(ev.TECO, hits...)
		mu.Unlock()
		return err
	})
	run("City nearby", func(ctx context.Context) error {
		hits, err := c.lights(ctx, c.City, "", pointGeom(lon, lat), false)
		mu.Lock()
		ev.City = append(ev.City, hits...)
		mu.Unlock()
		return err
	})
	run("roadway", func(ctx context.Context) error {
		roads, err := c.roads(ctx, lon, lat)
		mu.Lock()
		ev.Roads = append(ev.Roads, roads...)
		mu.Unlock()
		return err
	})
	run("city limits", func(ctx context.Context) error {
		inside, err := c.inside(ctx, lon, lat)
		mu.Lock()
		ev.InCity = inside
		mu.Unlock()
		return err
	})
	run("FDOT RCI", func(ctx context.Context) error {
		name, on, err := c.fdot(ctx, lon, lat)
		mu.Lock()
		if on {
			ev.OnFDOT = true
			ev.FDOTName = name
		}
		mu.Unlock()
		return err
	})
	if c.ZIP != "" {
		// The ZIP only fills a convenience field, so a failure leaves it blank without a routing note.
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Same deadline as a layer, so the optional ZIP never outlasts the ownership lookups' budget.
			zctx, zcancel := context.WithTimeout(ctx, layerTimeout)
			defer zcancel()
			if zip, err := c.zip(zctx, lon, lat); err == nil {
				mu.Lock()
				ev.Zip = zip
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return Decision{}, ctx.Err()
	}
	ev.InventoryRadius = c.InventoryRadius
	ev.RoadRadius = c.RoadRadius
	return Decide(lon, lat, tag, ev), nil
}

func pointGeom(lon, lat float64) string {
	return strconvFormat(lon) + "," + strconvFormat(lat)
}

func strconvFormat(n float64) string {
	return trimFloat(fmt.Sprintf("%.6f", n))
}

func trimFloat(s string) string {
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	return s
}

func (c *Client) lights(ctx context.Context, endpoint, where, geom string, teco bool) ([]Hit, error) {
	q := url.Values{}
	if where != "" {
		q.Set("where", where)
	} else {
		q.Set("where", "1=1")
	}
	if geom != "" {
		q.Set("geometry", geom)
		q.Set("geometryType", "esriGeometryPoint")
		q.Set("inSR", "4326")
		q.Set("spatialRel", "esriSpatialRelIntersects")
		q.Set("distance", fmt.Sprintf("%.0f", c.InventoryRadius))
		q.Set("units", "esriSRUnit_Meter")
	}
	if teco {
		q.Set("outFields", "Legacy_Grid_Number,Location,Description")
	} else {
		q.Set("outFields", "POLEID,MAINTAINEDBY,OWNEDBY,LEGACYGRID,FACILITYID,LIGHTTYPE")
	}
	q.Set("returnGeometry", "true")
	q.Set("outSR", "4326")
	q.Set("resultRecordCount", "25")
	body, err := c.get(ctx, endpoint, q)
	if err != nil {
		return nil, err
	}
	feats, err := parseFeatures(body)
	if err != nil {
		return nil, err
	}
	out := make([]Hit, 0, len(feats))
	for _, f := range feats {
		h := Hit{
			MaintainedBy: attrString(f.Attributes, "MAINTAINEDBY", "MaintainedBy"),
			OwnedBy:      attrString(f.Attributes, "OWNEDBY", "OwnedBy"),
			Location:     attrString(f.Attributes, "Location", "LOCATION"),
			Description:  attrString(f.Attributes, "Description", "LIGHTTYPE"),
			LegacyGrid:   attrString(f.Attributes, "LEGACYGRID", "LegacyGrid"),
		}
		if teco {
			h.ID = attrString(f.Attributes, "Legacy_Grid_Number")
			h.Description = attrString(f.Attributes, "Description")
		} else {
			h.ID = attrString(f.Attributes, "POLEID")
		}
		lon, lat, ok := f.point()
		if ok {
			h.Lon, h.Lat = lon, lat
			if geom != "" {
				parts := strings.Split(geom, ",")
				if len(parts) == 2 {
					qlon, qlat := parsePair(parts[0], parts[1])
					h.DistanceM = DistanceMeters(qlon, qlat, lon, lat)
				}
			}
		}
		if h.ID == "" && h.LegacyGrid == "" {
			continue
		}
		out = append(out, h)
	}
	return out, nil
}

func (c *Client) roads(ctx context.Context, lon, lat float64) ([]Road, error) {
	q := spatial(lon, lat, c.RoadRadius)
	q.Set("outFields", "authrty,street,frstnm,tostnm")
	q.Set("returnGeometry", "true")
	q.Set("outSR", "4326")
	body, err := c.get(ctx, c.Roads, q)
	if err != nil {
		return nil, err
	}
	feats, err := parseFeatures(body)
	if err != nil {
		return nil, err
	}
	out := make([]Road, 0, len(feats))
	for _, f := range feats {
		paths, ok := f.paths()
		dist := 0.0
		if ok {
			dist = PolylineDistanceMeters(lon, lat, paths)
		}
		out = append(out, Road{
			Authority: strings.ToUpper(attrString(f.Attributes, "authrty", "AUTHRTY")),
			Name:      attrString(f.Attributes, "street", "STREET"),
			From:      attrString(f.Attributes, "frstnm"),
			To:        attrString(f.Attributes, "tostnm"),
			DistanceM: dist,
		})
	}
	return out, nil
}

func (c *Client) inside(ctx context.Context, lon, lat float64) (bool, error) {
	q := url.Values{}
	q.Set("where", "1=1")
	q.Set("geometry", pointGeom(lon, lat))
	q.Set("geometryType", "esriGeometryPoint")
	q.Set("inSR", "4326")
	q.Set("spatialRel", "esriSpatialRelIntersects")
	q.Set("outFields", "Municipality")
	q.Set("returnGeometry", "false")
	body, err := c.get(ctx, c.Limits, q)
	if err != nil {
		return false, err
	}
	feats, err := parseFeatures(body)
	if err != nil {
		return false, err
	}
	return len(feats) > 0, nil
}

func (c *Client) fdot(ctx context.Context, lon, lat float64) (string, bool, error) {
	q := spatial(lon, lat, c.RoadRadius)
	q.Set("outFields", "ROADWAY,ROUTE")
	q.Set("returnGeometry", "true")
	q.Set("outSR", "4326")
	q.Set("resultRecordCount", "5")
	body, err := c.get(ctx, c.FDOT, q)
	if err != nil {
		return "", false, err
	}
	feats, err := parseFeatures(body)
	if err != nil {
		return "", false, err
	}
	bestName := ""
	best := 1e18
	on := false
	for _, f := range feats {
		name := attrString(f.Attributes, "ROADWAY", "ROUTE")
		dist := 0.0
		if paths, ok := f.paths(); ok {
			dist = PolylineDistanceMeters(lon, lat, paths)
		}
		if dist <= c.RoadRadius {
			on = true
			if dist < best {
				best = dist
				bestName = name
			}
		}
	}
	return bestName, on, nil
}

func (c *Client) zip(ctx context.Context, lon, lat float64) (string, error) {
	q := url.Values{}
	q.Set("where", "1=1")
	q.Set("geometry", pointGeom(lon, lat))
	q.Set("geometryType", "esriGeometryPoint")
	q.Set("inSR", "4326")
	q.Set("spatialRel", "esriSpatialRelIntersects")
	q.Set("outFields", "ZCTA5")
	q.Set("returnGeometry", "false")
	body, err := c.get(ctx, c.ZIP, q)
	if err != nil {
		return "", err
	}
	feats, err := parseFeatures(body)
	if err != nil {
		return "", err
	}
	for _, f := range feats {
		if z := attrString(f.Attributes, "ZCTA5"); len(z) == 5 {
			return z, nil
		}
	}
	return "", nil
}

func spatial(lon, lat, radius float64) url.Values {
	q := url.Values{}
	q.Set("where", "1=1")
	q.Set("geometry", pointGeom(lon, lat))
	q.Set("geometryType", "esriGeometryPoint")
	q.Set("inSR", "4326")
	q.Set("spatialRel", "esriSpatialRelIntersects")
	q.Set("distance", fmt.Sprintf("%.0f", radius))
	q.Set("units", "esriSRUnit_Meter")
	return q
}

func (c *Client) get(ctx context.Context, endpoint string, q url.Values) ([]byte, error) {
	if endpoint == "" {
		return nil, fmt.Errorf("query endpoint is not configured")
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	q.Set("f", "json")
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	ua := c.UserAgent
	if ua == "" {
		ua = browserUA
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "application/json")
	ht := c.HTTP
	if ht == nil {
		ht = http.DefaultClient
	}
	resp, err := ht.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, u.Host)
	}
	return body, nil
}

type feature struct {
	Attributes map[string]any  `json:"attributes"`
	Geometry   json.RawMessage `json:"geometry"`
}

func parseFeatures(body []byte) ([]feature, error) {
	var wrap struct {
		Features []feature `json:"features"`
		Error    *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &wrap); err != nil {
		return nil, err
	}
	if wrap.Error != nil && wrap.Error.Message != "" {
		return nil, fmt.Errorf("%s", wrap.Error.Message)
	}
	return wrap.Features, nil
}

func (f feature) point() (lon, lat float64, ok bool) {
	var g struct {
		X float64 `json:"x"`
		Y float64 `json:"y"`
	}
	if json.Unmarshal(f.Geometry, &g) != nil || (g.X == 0 && g.Y == 0) {
		return 0, 0, false
	}
	return g.X, g.Y, true
}

func (f feature) paths() ([][][2]float64, bool) {
	var g struct {
		Paths [][][]float64 `json:"paths"`
	}
	if json.Unmarshal(f.Geometry, &g) != nil || len(g.Paths) == 0 {
		return nil, false
	}
	out := make([][][2]float64, 0, len(g.Paths))
	for _, path := range g.Paths {
		line := make([][2]float64, 0, len(path))
		for _, pt := range path {
			if len(pt) < 2 {
				continue
			}
			line = append(line, [2]float64{pt[0], pt[1]})
		}
		if len(line) > 0 {
			out = append(out, line)
		}
	}
	return out, len(out) > 0
}

func attrString(m map[string]any, keys ...string) string {
	if m == nil {
		return ""
	}
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case string:
			s := strings.TrimSpace(t)
			if s != "" && !strings.EqualFold(s, "null") {
				return s
			}
		case float64:
			s := FormatGrid(t)
			if s != "" && s != "0" {
				return s
			}
		}
	}
	return ""
}

func parsePair(a, b string) (float64, float64) {
	var x, y float64
	fmt.Sscan(a, &x)
	fmt.Sscan(b, &y)
	return x, y
}

// TECOWhere returns the ArcGIS where clause for a legacy grid, or an error for anything else.
// City pole tags must not be interpolated into this clause.
func TECOWhere(tag string) (string, error) {
	tag = NormalizeTag(tag)
	if !IsTECOGrid(tag) {
		return "", fmt.Errorf("%q is not a TECO legacy grid number", tag)
	}
	return "Legacy_Grid_Number = " + tag, nil
}
