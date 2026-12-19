package dashboard

import (
	"encoding/json"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// columns is the width of a Grafana dashboard.
const columns = 24

// The data sources of a Grafana dashboard are variables, so that the same
// file works in every Grafana.
const (
	metricsSource = "${metrics}"
	logsSource    = "${logs}"
	tracesSource  = "${traces}"
)

// Keys of the Grafana dashboard format that many objects have.
const (
	keyType  = "type"
	keyMode  = "mode"
	keyValue = "value"
	keyColor = "color"
	keyQuery = "query"
)

// object is a JSON object of the Grafana dashboard format.
type object map[string]any

// Grafana writes the board as a Grafana dashboard. The result can be
// imported by hand, provisioned from a file, or put into a ConfigMap for
// the Grafana sidecar.
func Grafana(board Board) ([]byte, humane.Error) {
	panels := []object{}
	next := 1
	top := 0

	for _, row := range board.Rows {
		header := object{"id": next, keyType: "row", "title": row.Title, "collapsed": row.Collapsed, "gridPos": object{"h": 1, "w": columns, "x": 0, "y": top}, "panels": []object{}}
		next++
		top++

		placed, bottom := place(row.Panels, top, &next)
		top = bottom

		if row.Collapsed {
			header["panels"] = placed
			panels = append(panels, header)

			continue
		}

		panels = append(append(panels, header), placed...)
	}

	content, encodeErr := json.MarshalIndent(object{
		"uid": board.ID, "title": board.Title, "description": board.Description, "tags": []string{"aigw"},
		"schemaVersion": 41, "editable": true, "graphTooltip": 1, "refresh": "30s",
		"time":       object{"from": "now-1h", "to": "now"},
		"templating": object{"list": variables()},
		"panels":     panels,
	}, "", "  ")
	if encodeErr != nil {
		return nil, humane.Wrap(encodeErr, "The dashboard can't be written.", "Report this as a bug.")
	}

	return append(content, '\n'), nil
}

// place lays the panels of a row out from left to right and returns them
// with the first free line below.
func place(panels []Panel, top int, next *int) ([]object, int) {
	placed := make([]object, 0, len(panels))
	left, tallest := 0, 0

	for _, panel := range panels {
		width, height := size(panel)
		if left+width > columns {
			top += tallest
			left, tallest = 0, 0
		}

		drawn := draw(panel)
		drawn["id"] = *next
		drawn["gridPos"] = object{"h": height, "w": width, "x": left, "y": top}
		*next++

		placed = append(placed, drawn)
		left += width
		tallest = max(tallest, height)
	}

	return placed, top + tallest
}

// size returns the width and height of a panel.
func size(panel Panel) (int, int) {
	width, height := panel.Width, panel.Height
	if width == 0 {
		width = 8
	}

	if height == 0 {
		height = 8
		if panel.Kind == KindStat {
			height = 4
		}
	}

	return width, height
}

// draw returns a panel in the Grafana format, without its place.
func draw(panel Panel) object {
	drawn := object{"title": panel.Title, "description": panel.Description}

	switch panel.Kind {
	case KindText:
		drawn[keyType] = "text"
		drawn["options"] = object{keyMode: "markdown", "content": panel.Text}
	case KindLogs:
		drawn[keyType] = "logs"
		drawn["datasource"] = source("loki", logsSource)
		drawn["targets"] = targets(panel, "loki", logsSource)
		drawn["options"] = object{"showTime": true, "wrapLogMessage": false, "prettifyLogMessage": false, "enableLogDetails": true, "sortOrder": "Descending", "dedupStrategy": "none"}
	case KindTraces:
		drawn[keyType] = "table"
		drawn["datasource"] = source("tempo", tracesSource)
		drawn["targets"] = targets(panel, "tempo", tracesSource)
		drawn["options"] = object{"showHeader": true, "sortBy": []object{{"displayName": "Duration", "desc": true}}}
	case KindStat:
		drawn[keyType] = "stat"
		drawn["options"] = object{"reduceOptions": object{"calcs": []string{"lastNotNull"}}, "colorMode": "value", "graphMode": "area", "textMode": "value"}
		measured(drawn, panel)
	case KindBars:
		drawn[keyType] = "bargauge"
		drawn["options"] = object{"reduceOptions": object{"calcs": []string{"lastNotNull"}}, "orientation": "horizontal", "displayMode": "basic", "valueMode": "color", "showUnfilled": false, "namePlacement": "left"}
		measured(drawn, panel)
	case KindSeries:
		drawn[keyType] = "timeseries"
		drawn["options"] = object{
			"legend":  object{"displayMode": "table", "placement": "bottom", "calcs": []string{"mean", "max"}},
			"tooltip": object{keyMode: "multi", "sort": "desc"},
		}
		measured(drawn, panel)
	}

	return drawn
}

// measured fills in what the panels with numbers share.
func measured(drawn object, panel Panel) {
	custom := object{"fillOpacity": 8, "lineWidth": 1, "showPoints": "never", "spanNulls": false}
	if panel.Stacked {
		custom["stacking"] = object{keyMode: "normal"}
		custom["fillOpacity"] = 55
	}

	defaults := object{"unit": panel.Unit, "custom": custom, keyColor: object{keyMode: "palette-classic"}, "thresholds": thresholds(panel)}
	if panel.Unit == UnitShare {
		defaults["min"] = 0
		defaults["max"] = 1
	}

	if panel.Kind != KindSeries {
		delete(defaults, "custom")

		defaults[keyColor] = object{keyMode: "thresholds"}
		defaults["noValue"] = "0"
	}

	drawn["datasource"] = source("prometheus", metricsSource)
	drawn["targets"] = targets(panel, "prometheus", metricsSource)
	drawn["fieldConfig"] = object{"defaults": defaults, "overrides": []object{}}
}

// thresholds colors the values of a panel.
func thresholds(panel Panel) object {
	const good, bad, worse = "green", "orange", "red"

	if panel.Bad == 0 && panel.Worse == 0 {
		return object{keyMode: "absolute", "steps": []object{{keyColor: "blue", keyValue: nil}}}
	}

	if panel.Falling {
		return object{keyMode: "absolute", "steps": []object{{keyColor: worse, keyValue: nil}, {keyColor: bad, keyValue: panel.Worse}, {keyColor: good, keyValue: panel.Bad}}}
	}

	return object{keyMode: "absolute", "steps": []object{{keyColor: good, keyValue: nil}, {keyColor: bad, keyValue: panel.Bad}, {keyColor: worse, keyValue: panel.Worse}}}
}

// targets returns the queries of a panel.
func targets(panel Panel, kind, uid string) []object {
	asked := make([]object, 0, len(panel.Queries))

	for index, query := range panel.Queries {
		target := object{"refId": string(rune('A' + index)), "datasource": source(kind, uid)}

		switch kind {
		case "loki":
			target["expr"] = query.Ask
			target["queryType"] = "range"
			target["maxLines"] = 200
		case "tempo":
			target[keyQuery] = query.Ask
			target["queryType"] = "traceql"
			target["tableType"] = "traces"
			target["limit"] = 20
		default:
			target["expr"] = query.Ask
			target["legendFormat"] = query.Name
			target["instant"] = panel.Kind == KindBars
			target["range"] = panel.Kind != KindBars
		}

		asked = append(asked, target)
	}

	return asked
}

func source(kind, uid string) object { return object{keyType: kind, "uid": uid} }

// variables are the pickers at the top of the dashboard.
func variables() []object {
	picker := func(name, label, kind string) object {
		return object{"name": name, "label": label, keyType: "datasource", keyQuery: kind, "current": object{}, "hide": 0}
	}
	filter := func(name, label, labelName, metric string) object {
		return object{
			"name": name, "label": label, keyType: "query", "datasource": source("prometheus", metricsSource),
			keyQuery:  object{"qryType": 1, keyQuery: "label_values(" + metric + ", " + labelName + ")"},
			"refresh": 2, "sort": 1, "multi": true, "includeAll": true, "allValue": ".*",
			"current": object{"text": "All", keyValue: "$__all"},
		}
	}

	return []object{
		picker("metrics", "Metrics", "prometheus"), picker("logs", "Logs", "loki"), picker("traces", "Traces", "tempo"),
		filter("model", "Model", "model", "aigw_requests_total"),
		filter("upstream", "Provider", "upstream", "aigw_requests_total"),
		filter("client", "Program", "client", "aigw_requests_total"),
	}
}
