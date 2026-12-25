package handlers

import (
	"regexp"
	"strings"

	"github.com/Kevalgor12/tok-proxy/internal/run"
	"github.com/Kevalgor12/tok-proxy/internal/util"
)

// Package managers other than npm's: pip, uv, bundle, gem, and Prisma's code generator.

var (
	pipSatisfied = regexp.MustCompile(`^Requirement already satisfied: `)
	pipNoise     = regexp.MustCompile(`^(?:Requirement already satisfied: .*|Collecting .*|Looking in (?:indexes|links): .*|Obtaining .*|Installing collected packages: .*` +
		`|Building wheels? for .*|Successfully built .*|\s*(?:Downloading|Using cached|Preparing metadata|Installing build dependencies|Getting requirements to build|` +
		`Building wheel|Building editable|Checking if build backend|Created wheel|Stored in directory|Attempting uninstall|Found existing installation|` +
		`Uninstalling|Successfully uninstalled|Running command) ?.*|\s*[━╸╺]+ .*|\s*\|?[█▉▊▋▌▍▎▏][█▉▊▋▌▍▎▏ ]*\| .*|\[notice\] .*)$`)
	pipNotice   = regexp.MustCompile(`^\[notice\] `)
	uvNoise     = regexp.MustCompile(`^\s*(?:(?:Downloading|Downloaded|Building|Built|Preparing|Prepared|Resolving) .*|(?:Updating|Updated) \S+://.*)$`)
	bundleNoise = regexp.MustCompile(`^(?:Using \S+ [^(]*(?:\(at .*)?|Fetching .*|Resolving dependencies\.*|Use .bundle info .*|Bundled gems are installed into .*|\d+ installed gems? you directly depend on .*|\s+Run .bundle fund. for details)$`)
	gemNoise    = regexp.MustCompile(`^(?:Fetching .*|Parsing documentation for .*|Installing ri documentation for .*|Done installing documentation for .*)$`)
	prismaNoise = regexp.MustCompile(`^(?:Environment variables loaded from .*|Prisma schema loaded from .*|Loaded Prisma config from .*)$`)
	wideGapRe   = regexp.MustCompile(` {3,}`)
)

// HandlePip handles pip and pip3, which may belong to different Pythons.
func HandlePip(pip string, args []string, ultra bool) Result {
	r := execute(pip, args)
	words, cmdType := subcommand("pip", args)
	switch words[0] {
	case "uninstall":
		return messages(cmdType, r, ultra, pipNotice)
	case "install", "download", "wheel":
		raw := combined(r)
		text := tidy(raw, pipNoise)
		if text == "" && r.ExitCode == 0 && pipSatisfied.MatchString(raw) {
			text = "all requirements are already satisfied"
		}
		return focused(text, cmdType, r, ultra)
	case "list":
		return packageList(cmdType, r, ultra)
	}
	return content(cmdType, r, ultra)
}

// packageList shows a list of packages without the padding between names and versions.
func packageList(cmdType string, r run.Result, ultra bool) Result {
	return listing(wideGapRe.ReplaceAllString(util.StripAnsi(combined(r)), "  "), cmdType, r, ultra)
}

func HandleUv(args []string, ultra bool) Result {
	r := execute("uv", args)
	words, cmdType := subcommand("uv", args)
	switch words[0] {
	case "sync", "add", "remove", "lock":
		return messages(cmdType, r, ultra, uvNoise)
	case "pip":
		switch word(words, 1) {
		case "install", "uninstall", "sync":
			return messages(cmdType, r, ultra, uvNoise)
		case "list":
			return packageList(cmdType, r, ultra)
		}
	}
	return content(cmdType, r, ultra)
}

func HandleBundle(args []string, ultra bool) Result {
	r := execute("bundle", args)
	words, cmdType := subcommand("bundle", args)
	switch words[0] {
	case "", "install", "update", "add", "remove", "lock":
		return messages(cmdType, r, ultra, bundleNoise)
	}
	return content(cmdType, r, ultra)
}

func HandleGem(args []string, ultra bool) Result {
	r := execute("gem", args)
	words, cmdType := subcommand("gem", args)
	if strings.HasSuffix(words[0], "install") || words[0] == "update" {
		return messages(cmdType, r, ultra, gemNoise)
	}
	return content(cmdType, r, ultra)
}

func HandlePrisma(args []string, ultra bool) Result {
	r := execute("prisma", args)
	_, cmdType := subcommand("prisma", args)
	return messages(cmdType, r, ultra, prismaNoise)
}
