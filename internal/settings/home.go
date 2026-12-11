package settings

import (
	"errors"
	"slices"
	"strconv"
	"strings"
)

// The layout of the home page (docs/SCOPE.md 3.13). A list is written with
// commas, in the order shown; what it leaves out is hidden.
const (
	HomeSections        = "home.sections"
	HomeStatCards       = "home.stat_cards"
	HomeHiddenLibraries = "home.hidden_libraries"
	HomeDays            = "home.days"
	HomeMetric          = "home.metric"
	HomeRows            = "home.rows"
)

var (
	homeSections  = []string{"activity", "statistics", "libraries", "recently_added"}
	homeStatCards = []string{
		"top_movies", "popular_movies", "top_tv", "popular_tv", "top_music", "popular_music", "last_watched",
		"top_libraries", "top_users", "top_platforms", "most_concurrent",
	}
)

// List reads a list setting.
func List(text string) []string {
	if text == "" {
		return []string{}
	}
	return strings.Split(text, ",")
}

// listOf checks a list: every entry valid, none twice.
func listOf(valid func(string) bool, what string) func(any) error {
	return func(v any) error {
		text, _ := v.(string)
		entries := List(text)
		for i, entry := range entries {
			if !valid(entry) || slices.Contains(entries[:i], entry) {
				return errors.New("must list " + what + ", each once, with commas between")
			}
		}
		return nil
	}
}

func from(low, high int64) func(any) error {
	return func(v any) error {
		if n, ok := v.(int64); !ok || n < low || n > high {
			return errors.New("must be from " + strconv.FormatInt(low, 10) + " to " + strconv.FormatInt(high, 10))
		}
		return nil
	}
}

func homeDefinitions() []Definition {
	member := func(set []string) func(string) bool {
		return func(s string) bool { return slices.Contains(set, s) }
	}
	number := func(s string) bool {
		n, err := strconv.ParseInt(s, 10, 64)
		return err == nil && n > 0
	}
	return []Definition{
		{Key: HomeSections, Kind: Text, Default: strings.Join(homeSections, ","),
			Check: listOf(member(homeSections), "sections of "+strings.Join(homeSections, ", "))},
		{Key: HomeStatCards, Kind: Text, Default: strings.Join(homeStatCards, ","),
			Check: listOf(member(homeStatCards), "statistics cards")},
		{Key: HomeHiddenLibraries, Kind: Text, Default: "", Check: listOf(number, "library ids")},
		{Key: HomeDays, Kind: Int, Default: int64(30), Check: from(1, 3660)},
		{Key: HomeRows, Kind: Int, Default: int64(10), Check: from(1, 50)},
		{Key: HomeMetric, Kind: Text, Default: "plays", Check: func(v any) error {
			if v != "plays" && v != "duration" {
				return errors.New("must be plays or duration")
			}
			return nil
		}},
	}
}
