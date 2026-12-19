package anthropic

import (
	"regexp"
	"strconv"
)

// family finds the model in the many strings that providers use for it, such
// as us.anthropic.claude-opus-5-5 or claude-opus-4-5@20251101.
var family = regexp.MustCompile(`claude-([a-z]+)-(\d+)(?:-(\d{1,2})(?:\D|$))?`)

// oldFamily matches names such as claude-3-5-sonnet, which have the version
// first.
var oldFamily = regexp.MustCompile(`claude-\d`)

// traits are the few differences between Claude models that decide whether a
// request is accepted. A name that says nothing, such as the name of an Azure
// deployment, gets the rules of the newest models, which are the strictest.
type traits struct {
	// systemTurns allows messages with the role `system`.
	systemTurns bool

	// sampling allows temperature and top_p.
	sampling bool

	// forcedChoice allows tool_choice `any` and `tool`.
	forcedChoice bool

	// adaptive allows `thinking: adaptive` and an effort.
	adaptive bool

	// xhigh allows the effort between high and max.
	xhigh bool
}

// The versions as major*100 + minor.
const (
	version46 = 406
	version47 = 407
	version48 = 408
	version50 = 500
	version51 = 501
	version55 = 505

	versionStep = 100
)

func traitsOf(model string) traits {
	match := family.FindStringSubmatch(model)
	if match == nil {
		if oldFamily.MatchString(model) {
			return traits{sampling: true, forcedChoice: true}
		}

		return traits{systemTurns: true, adaptive: true, xhigh: true}
	}

	// The expression only matches digits, and an empty minor version is 0.
	major, _ := strconv.Atoi(match[2])
	minor, _ := strconv.Atoi(match[3])
	version := major*versionStep + minor

	// Where a family got a feature later than the others.
	systemSince, forcedUntil := version55, version55

	switch match[1] {
	case "opus":
		systemSince = version48
	case "fable", "mythos":
		systemSince, forcedUntil = version50, version51
	case "haiku":
		// Haiku 5.5 is the one current model that still accepts a forced call.
		forcedUntil = version55 + 1
	}

	return traits{
		systemTurns:  version >= systemSince,
		sampling:     version <= version46,
		forcedChoice: version < forcedUntil,
		adaptive:     version >= version46,
		xhigh:        version >= version47,
	}
}
