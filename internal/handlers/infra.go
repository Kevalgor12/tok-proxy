package handlers

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/run"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// Infrastructure as code: pulumi and terraform.

var (
	pulumiNoise = regexp.MustCompile(`^(?:@ .*|\s*\.+\s*|View (?:Live|in Browser).*)$`)

	terraformNoise = regexp.MustCompile(`^(?:\S.*: (?:Refreshing state\.\.\..*|Reading\.\.\.|Read complete after .*|Creating\.\.\.|Still \w+\.\.\..*|Modifying\.\.\..*|Destroying\.\.\..*)` +
		`|Terraform used the selected providers to generate the following execution|plan\. Resource actions are indicated with the following symbols:` +
		`|Terraform will perform the following actions:|Acquiring state lock\..*|Releasing state lock\..*|\s*(?:[+~-]|-/\+|\+/-|<=) (?:create|destroy|update in-place|read \(data resources\)|destroy and then create replacement|create replacement and then destroy)|─+)$`)
	tfResourceRe = regexp.MustCompile(`^  # \S.*$`)
	tfOpensRe    = regexp.MustCompile(`^\s*(?:([-+~<=/]+) )?(?:resource|data) "[^"]+" "[^"]+" \{$`)
	tfChangeRe   = regexp.MustCompile(`^\s*[-+~] |# forces replacement`)

	// infraMatters matches what a long plan must show: errors, and what goes away or is replaced.
	infraMatters = regexp.MustCompile(`(?i)error|\bfail|\bdestr(?:oy|uction)|\breplace|\bdelet(?:e|ing)`)
)

func HandlePulumi(args []string, ultra bool) Result {
	r := execute("pulumi", args)
	_, cmdType := subcommand("pulumi", args)
	return plan(tidy(combined(r), pulumiNoise), cmdType, r, ultra)
}

// plan shows what will change or has changed. Of a long one it keeps the start, the end, and what
// is destroyed or replaced in between.
func plan(text, cmdType string, r run.Result, ultra bool) Result {
	return finalize(util.FocusOn(infraMatters.MatchString, text, lines(contentLines, ultra)), r, combined(r), cmdType)
}

func HandleTerraform(args []string, ultra bool) Result {
	r := execute("terraform", args)
	words, cmdType := subcommand("terraform", args)
	switch words[0] {
	case "plan", "apply", "destroy":
	case "show", "state", "output", "providers", "graph", "console":
		return content(cmdType, r, ultra)
	default:
		return messages(cmdType, r, ultra, terraformNoise)
	}
	return plan(terraformPlan(tidy(combined(r), terraformNoise)), cmdType, r, ultra)
}

// terraformPlan shortens each resource of a plan to the line that says what will happen to it.
// For one that is updated or replaced, the values that change follow. The other attributes,
// which repeat the configuration, are counted at the end.
func terraformPlan(text string) string {
	var out []string
	left := 0
	inResource, changes := false, false
	for _, line := range strings.Split(text, "\n") {
		switch {
		case tfResourceRe.MatchString(line):
			inResource = false
		case tfOpensRe.MatchString(line):
			sign := tfOpensRe.FindStringSubmatch(line)[1]
			inResource, changes = true, strings.ContainsAny(sign, "~/")
			continue
		case inResource && line == "    }":
			inResource = false
			continue
		case inResource && (!changes || !tfChangeRe.MatchString(line) || strings.HasSuffix(line, "= (known after apply)")):
			left++
			continue
		}
		out = append(out, line)
	}
	if left > 0 {
		out = append(out, fmt.Sprintf("[+%d more attribute lines]", left))
	}
	return strings.Join(out, "\n")
}
