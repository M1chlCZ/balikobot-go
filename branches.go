package balikobot

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"

	"github.com/m1chlcz/balikobot-go/carrier"
	"github.com/m1chlcz/balikobot-go/country"
)

// earthRadiusKM is the mean Earth radius used for the great-circle distance
// between a reference point and a branch.
const earthRadiusKM = 6371.0088

// searchFold maps the lowercase Czech, Slovak and common European letters with
// diacritics to their base letter, so a branch search ignores diacritics.
var searchFold = map[rune]rune{
	'á': 'a', 'ä': 'a', 'à': 'a', 'â': 'a', 'ã': 'a', 'å': 'a', 'ā': 'a',
	'č': 'c', 'ć': 'c', 'ç': 'c',
	'ď': 'd', 'đ': 'd',
	'é': 'e', 'ě': 'e', 'è': 'e', 'ê': 'e', 'ë': 'e', 'ē': 'e', 'ę': 'e',
	'ğ': 'g',
	'í': 'i', 'ì': 'i', 'î': 'i', 'ï': 'i', 'ī': 'i',
	'ĺ': 'l', 'ľ': 'l', 'ł': 'l',
	'ň': 'n', 'ń': 'n', 'ñ': 'n',
	'ó': 'o', 'ö': 'o', 'ô': 'o', 'ò': 'o', 'õ': 'o', 'ø': 'o', 'ō': 'o', 'ő': 'o',
	'ř': 'r', 'ŕ': 'r',
	'š': 's', 'ś': 's', 'ş': 's',
	'ť': 't', 'ţ': 't',
	'ú': 'u', 'ů': 'u', 'ü': 'u', 'ù': 'u', 'û': 'u', 'ū': 'u', 'ű': 'u',
	'ý': 'y', 'ÿ': 'y',
	'ž': 'z', 'ź': 'z', 'ż': 'z',
}

// SearchBranches returns the branches of one carrier service in one country
// whose name, city or ZIP contains query. The comparison folds case and Czech
// diacritics, so "holesovice" matches "Holešovice" and "PLZEN" matches
// "Plzeň". The street is not searched. The call reads the branch list through
// Branches, so Config.RetryPolicy applies to it.
//
// The carrier and country values accept any well-formed code and are
// normalized like carrier.FromString and country.FromString do. A blank query
// or a malformed code returns ErrInvalidRequest before any request is sent.
// The result keeps the order of the provider list.
func (client *Client) SearchBranches(
	ctx context.Context,
	carrierCode string,
	service string,
	countryCode string,
	query string,
) ([]Branch, error) {
	needle := foldSearchText(query)
	if needle == "" {
		return nil, ErrInvalidRequest
	}
	branches, err := client.discoverBranches(ctx, carrierCode, service, countryCode)
	if err != nil {
		return nil, err
	}
	found := make([]Branch, 0, len(branches))
	for _, branch := range branches {
		if branchMatchesQuery(branch, needle) {
			found = append(found, branch)
		}
	}
	return found, nil
}

// NearestBranches returns the branches of one carrier service in one country
// sorted by great-circle distance from the reference point, closest first. A
// branch without a valid coordinate pair is skipped. Equal distances are
// ordered by branch ID, so the order is stable. A limit of zero or less
// returns every branch with coordinates; a positive limit returns at most
// that many. The call reads the branch list through Branches, so
// Config.RetryPolicy applies to it.
//
// The carrier and country values accept any well-formed code and are
// normalized like carrier.FromString and country.FromString do. A reference
// point outside the valid range, a NaN or infinite coordinate or a malformed
// code returns ErrInvalidRequest before any request is sent.
func (client *Client) NearestBranches(
	ctx context.Context,
	carrierCode string,
	service string,
	countryCode string,
	latitude float64,
	longitude float64,
	limit int,
) ([]Branch, error) {
	if !validReferencePoint(latitude, longitude) {
		return nil, ErrInvalidRequest
	}
	branches, err := client.discoverBranches(ctx, carrierCode, service, countryCode)
	if err != nil {
		return nil, err
	}
	type candidate struct {
		branch   Branch
		distance float64
	}
	candidates := make([]candidate, 0, len(branches))
	for _, branch := range branches {
		if branch.Latitude == nil || branch.Longitude == nil {
			continue
		}
		branchLatitude, branchLongitude := *branch.Latitude, *branch.Longitude
		if !validCoordinates(branchLatitude, branchLongitude) {
			continue
		}
		candidates = append(candidates, candidate{
			branch:   branch,
			distance: greatCircleDistanceKM(latitude, longitude, branchLatitude, branchLongitude),
		})
	}
	slices.SortStableFunc(candidates, func(left, right candidate) int {
		if compared := cmp.Compare(left.distance, right.distance); compared != 0 {
			return compared
		}
		return cmp.Compare(left.branch.ID, right.branch.ID)
	})
	found := make([]Branch, 0, len(candidates))
	for _, item := range candidates {
		if limit > 0 && len(found) >= limit {
			break
		}
		found = append(found, item.branch)
	}
	return found, nil
}

func (client *Client) discoverBranches(
	ctx context.Context,
	carrierCode string,
	service string,
	countryCode string,
) ([]Branch, error) {
	normalizedCarrier, err := carrier.FromString(carrierCode)
	if err != nil {
		return nil, ErrInvalidRequest
	}
	normalizedCountry, err := country.FromString(countryCode)
	if err != nil {
		return nil, ErrInvalidRequest
	}
	return client.Branches(ctx, normalizedCarrier, service, normalizedCountry)
}

func branchMatchesQuery(branch Branch, needle string) bool {
	return strings.Contains(foldSearchText(branch.Name), needle) ||
		strings.Contains(foldSearchText(branch.City), needle) ||
		strings.Contains(foldSearchText(branch.Zip), needle)
}

func foldSearchText(value string) string {
	lowered := strings.ToLower(strings.TrimSpace(value))
	if lowered == "" {
		return ""
	}
	var builder strings.Builder
	builder.Grow(len(lowered))
	for _, char := range lowered {
		if folded, ok := searchFold[char]; ok {
			builder.WriteRune(folded)
			continue
		}
		builder.WriteRune(char)
	}
	return builder.String()
}

func validReferencePoint(latitude, longitude float64) bool {
	if math.IsNaN(latitude) || math.IsNaN(longitude) ||
		math.IsInf(latitude, 0) || math.IsInf(longitude, 0) {
		return false
	}
	return latitude >= -90 && latitude <= 90 && longitude >= -180 && longitude <= 180
}

func greatCircleDistanceKM(
	fromLatitude float64,
	fromLongitude float64,
	toLatitude float64,
	toLongitude float64,
) float64 {
	fromLatitudeRadians := fromLatitude * math.Pi / 180
	fromLongitudeRadians := fromLongitude * math.Pi / 180
	toLatitudeRadians := toLatitude * math.Pi / 180
	toLongitudeRadians := toLongitude * math.Pi / 180
	deltaLatitude := toLatitudeRadians - fromLatitudeRadians
	deltaLongitude := toLongitudeRadians - fromLongitudeRadians
	haversine := math.Sin(deltaLatitude/2)*math.Sin(deltaLatitude/2) +
		math.Cos(fromLatitudeRadians)*math.Cos(toLatitudeRadians)*
			math.Sin(deltaLongitude/2)*math.Sin(deltaLongitude/2)
	return 2 * earthRadiusKM * math.Asin(math.Sqrt(min(1, haversine)))
}
