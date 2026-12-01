package balikobot

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/m1chlcz/balikobot-go/carrier"
	"github.com/m1chlcz/balikobot-go/country"
	"github.com/m1chlcz/balikobot-go/currency"
)

// AddPackageRequest is one package for the ADD method. The external reference
// EID makes ADD idempotent: a repeated request with an already stored EID
// returns the original record.
type AddPackageRequest struct {
	// EID is the external package reference. It must contain 8 to 40
	// alphanumeric or dash characters.
	EID string `json:"eid"`
	// ServiceType is the carrier service code, for example "1" or "VMCZ".
	ServiceType string `json:"service_type"`
	// RecName is the recipient name. RecName or RecFirm must be set.
	RecName string `json:"rec_name,omitempty"`
	// RecFirm is the recipient company. RecName or RecFirm must be set.
	RecFirm string `json:"rec_firm,omitempty"`
	// RecStreet is the recipient street. It is required.
	RecStreet string `json:"rec_street"`
	// RecCity is the recipient city. It is required.
	RecCity string `json:"rec_city"`
	// RecZip is the recipient postal code. It is required.
	RecZip string `json:"rec_zip"`
	// RecCountry is the ISO 3166-1 alpha-2 destination country. It is
	// required.
	RecCountry country.Code `json:"rec_country"`
	// RecPhone is the recipient phone. RecPhone or RecEmail must be set.
	RecPhone string `json:"rec_phone,omitempty"`
	// RecEmail is the recipient email. RecPhone or RecEmail must be set.
	RecEmail string `json:"rec_email,omitempty"`
	// BranchID is the pickup branch reference for branch delivery.
	BranchID string `json:"branch_id,omitempty"`
	// WeightKG is the package weight in kilograms. It must be positive and at
	// most 10000.
	WeightKG float64 `json:"weight"`
	// LengthCM is the package length in centimeters. It must be positive and
	// at most 1000.
	LengthCM float64 `json:"length"`
	// WidthCM is the package width in centimeters. It must be positive and at
	// most 1000.
	WidthCM float64 `json:"width"`
	// HeightCM is the package height in centimeters. It must be positive and
	// at most 1000.
	HeightCM float64 `json:"height"`
	// Price is the declared value in the currency of CODCurrency. It must not
	// be negative and at most 100000000.
	Price float64 `json:"price"`
	// CODPrice is the cash-on-delivery amount. It must not be negative and at
	// most 100000000. A positive amount requires VS.
	CODPrice float64 `json:"cod_price,omitzero"`
	// CODCurrency is the cash-on-delivery currency. Balíkobot carriers
	// validate this field even without a COD amount, so "CZK" or "EUR" is
	// required on every ADD.
	CODCurrency currency.Code `json:"cod_currency,omitempty"`
	// VS is the cash-on-delivery variable symbol. It must be set exactly when
	// CODPrice is positive and must be below 10000000000.
	VS *int64 `json:"vs,omitempty"`
}

// AddPackageResult is the accepted package record returned by ADD.
type AddPackageResult struct {
	// PackageID is the Balíkobot package reference used by labels, ORDER and
	// DROP.
	PackageID string
	// CarrierID is the carrier tracking number.
	CarrierID string
	// LabelURL is the provider label URL for this package.
	LabelURL string
}

// OverviewPackage is one open package entry returned by OVERVIEW.
type OverviewPackage struct {
	// EID is the external package reference stored by the provider.
	EID string
	// PackageID is the Balíkobot package reference.
	PackageID string
	// CarrierID is the carrier tracking number.
	CarrierID string
	// LabelURL is the provider label URL for this package.
	LabelURL string
}

type addResponse struct {
	Status   json.RawMessage    `json:"status"`
	Packages []addPackageStatus `json:"packages"`
}

type addPackageStatus struct {
	EID       string         `json:"eid"`
	Status    responseStatus `json:"status"`
	PackageID packageID      `json:"package_id"`
	CarrierID string         `json:"carrier_id"`
	LabelURL  string         `json:"label_url"`
}

type overviewResponse struct {
	Status   json.RawMessage         `json:"status"`
	Packages []overviewPackageStatus `json:"packages"`
}

type overviewPackageStatus struct {
	EID       string    `json:"eid"`
	PackageID packageID `json:"package_id"`
	CarrierID string    `json:"carrier_id"`
	LabelURL  string    `json:"label_url"`
}

type labelsResponse struct {
	Status    json.RawMessage `json:"status"`
	LabelsURL string          `json:"labels_url"`
}

type orderViewResponse struct {
	Status     json.RawMessage `json:"status"`
	OrderID    string          `json:"order_id"`
	PackageIDs []packageID     `json:"package_ids"`
	LabelsURL  string          `json:"labels_url"`
}

type labelBody struct {
	body      []byte
	mediaType string
}

type packageID struct {
	value string
	set   bool
}

// UnmarshalJSON accepts string and integer package ids. Any other shape or an
// unusable identifier fails the whole response.
func (id *packageID) UnmarshalJSON(raw []byte) error {
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		if jsonRawKind(raw) != '0' {
			return errors.New("invalid Balíkobot package id")
		}
		encoded := string(raw)
		if strings.ContainsAny(encoded, ".eE") {
			return errors.New("invalid Balíkobot package id")
		}
		text = encoded
	}
	if !utf8.ValidString(text) || len(text) == 0 || len(text) > identifierLimit ||
		strings.ContainsAny(text, "\r\n\x00") {
		return errors.New("invalid Balíkobot package id")
	}
	id.value = text
	id.set = true
	return nil
}

func validateAddPackage(request AddPackageRequest) error {
	if !eidPattern.MatchString(request.EID) {
		return ErrInvalidRequest
	}
	return validateAddSnapshot(request)
}

func validateAddSnapshot(request AddPackageRequest) error {
	if err := validateAddIdentity(request); err != nil {
		return err
	}
	if err := validateAddRecipient(request); err != nil {
		return err
	}
	return validateAddParcel(request)
}

func validateAddIdentity(request AddPackageRequest) error {
	switch {
	case !eidPattern.MatchString(request.EID):
		return ErrInvalidRequest
	case !servicePattern.MatchString(request.ServiceType):
		return ErrInvalidRequest
	case request.RecName == "" && request.RecFirm == "":
		return ErrInvalidRequest
	case request.RecPhone == "" && request.RecEmail == "":
		return ErrInvalidRequest
	case request.CODCurrency != currency.CZK && request.CODCurrency != currency.EUR:
		return ErrInvalidRequest
	case request.CODPrice > 0 && request.VS == nil:
		return ErrInvalidRequest
	case request.CODPrice == 0 && request.VS != nil:
		return ErrInvalidRequest
	}
	return nil
}

func validateAddRecipient(request AddPackageRequest) error {
	for _, field := range []string{
		request.RecName, request.RecFirm, request.RecStreet, request.RecCity,
		request.RecZip, request.RecPhone, request.RecEmail,
	} {
		if !validBranchField(field, addFieldLimit) {
			return ErrInvalidRequest
		}
	}
	switch {
	case request.RecStreet == "" || request.RecCity == "" ||
		request.RecZip == "" || !request.RecCountry.Valid():
		return ErrInvalidRequest
	case request.BranchID != "" && !branchIDPattern.MatchString(request.BranchID):
		return ErrInvalidRequest
	}
	return nil
}

func validateAddParcel(request AddPackageRequest) error {
	switch {
	case request.WeightKG <= 0 || request.WeightKG > 10_000 ||
		request.LengthCM <= 0 || request.LengthCM > 1_000 ||
		request.WidthCM <= 0 || request.WidthCM > 1_000 ||
		request.HeightCM <= 0 || request.HeightCM > 1_000:
		return ErrInvalidRequest
	case request.Price < 0 || request.Price > 100_000_000 ||
		request.CODPrice < 0 || request.CODPrice > 100_000_000:
		return ErrInvalidRequest
	case request.VS != nil && (*request.VS < 0 || *request.VS >= trackReferenceModulus):
		return ErrInvalidRequest
	}
	return nil
}

// ResolveBranchID derives the branch_id that ADD expects from a stored branch
// of a carrier. Česká pošta service 10 (Balík na poštu) requires the real
// branch id since 2027-01-01; its other services and Slovenská pošta use the
// branch ZIP without spaces. The Uloženka CP_NP service does the same, PPL
// strips the KM prefix, and every other carrier uses the stored branch id
// unchanged.
func ResolveBranchID(carrierCode carrier.Code, service, branchID, branchZip string) string {
	switch carrierCode {
	case carrier.CP:
		if service == "10" {
			return branchID
		}
		return strings.ReplaceAll(branchZip, " ", "")
	case carrier.SP:
		return strings.ReplaceAll(branchZip, " ", "")
	case carrier.ULOZENKA:
		if service == "CP_NP" {
			return strings.ReplaceAll(branchZip, " ", "")
		}
		return branchID
	case carrier.PPL:
		return strings.TrimPrefix(branchID, "KM")
	case carrier.DPD, carrier.DPDCZ, carrier.DPDSK, carrier.GEIS, carrier.GLS,
		carrier.INTIME, carrier.CESKAPOSTA, carrier.BALIKOVNA, carrier.ZASILKOVNA:
		return branchID
	default:
		return branchID
	}
}

// AddPackage calls the ADD method with one package. ADD is idempotent on EID:
// a repeated request with an already stored EID returns status 208 together
// with the original record, which maps to a successful result.
func (client *Client) AddPackage(
	ctx context.Context,
	carrierCode carrier.Code,
	request AddPackageRequest,
) (AddPackageResult, error) {
	if client == nil || client.client == nil ||
		!carrierCode.Valid() ||
		validateAddPackage(request) != nil {
		return AddPackageResult{}, ErrInvalidRequest
	}
	response, err := client.request(
		ctx, http.MethodPost, "/"+string(carrierCode)+"/add",
		map[string]any{"packages": []AddPackageRequest{request}},
	)
	if err != nil {
		return AddPackageResult{}, dispatchError(err)
	}
	defer response.Body.Close()
	statusErr := addHTTPStatus(response)
	if statusErr != nil && (response.StatusCode < http.StatusBadRequest ||
		response.StatusCode >= 600 || !isJSONResponse(response)) {
		return AddPackageResult{}, statusErr
	}
	body, err := readResponseBody(ctx, response.Body, client.maxResponseBytes)
	if err != nil {
		if statusErr != nil {
			return AddPackageResult{}, statusErr
		}
		return AddPackageResult{}, ErrAmbiguous
	}
	if statusErr == nil {
		result, decodeErr := client.decodeAddPackage(body, request.EID)
		if decodeErr == nil {
			return result, nil
		}
		statusErr = decodeErr
	}
	if addCarrierOutage(body, request.EID) {
		return AddPackageResult{}, ErrCarrierOutage
	}
	return AddPackageResult{}, statusErr
}

func addCarrierOutage(body []byte, expectedEID string) bool {
	// Inspect only the failure fields. Carriers can omit or null the label fields.
	var reply struct {
		Packages []struct {
			EID    string         `json:"eid"`
			Status responseStatus `json:"status"`
			Errors []struct {
				Attribute string `json:"attribute"`
			} `json:"errors"`
		} `json:"packages"`
	}
	if jsonv2.Unmarshal(body, &reply) != nil || len(reply.Packages) != 1 {
		return false
	}
	entry := reply.Packages[0]
	if entry.EID != expectedEID || entry.Status.value < http.StatusBadRequest || entry.Status.value >= 600 {
		return false
	}
	for _, issue := range entry.Errors {
		if issue.Attribute == "carrier_error" {
			return true
		}
	}
	return false
}

func addHTTPStatus(response *http.Response) error {
	statusCode := response.StatusCode
	if statusCode == http.StatusTooManyRequests {
		return transientError(response)
	}
	if statusCode >= http.StatusInternalServerError {
		return &TransientError{}
	}
	if statusCode != http.StatusOK {
		if statusCode >= http.StatusOK && statusCode < http.StatusMultipleChoices {
			return ErrAmbiguous
		}
		if statusCode >= http.StatusBadRequest && statusCode < http.StatusInternalServerError {
			return ErrRejected
		}
		return ErrInvalidResponse
	}
	if !isJSONResponse(response) {
		return ErrAmbiguous
	}
	return nil
}

func (client *Client) decodeAddPackage(body []byte, expectedEID string) (AddPackageResult, error) {
	var result addResponse
	if json.Unmarshal(body, &result) != nil || len(result.Status) == 0 {
		return AddPackageResult{}, ErrAmbiguous
	}
	if err := topLevelStatusError(result.Status); err != nil {
		if errors.Is(err, ErrInvalidResponse) {
			return AddPackageResult{}, ErrAmbiguous
		}
		return AddPackageResult{}, err
	}
	if len(result.Packages) != 1 || result.Packages[0].EID != expectedEID {
		return AddPackageResult{}, ErrAmbiguous
	}
	entry := result.Packages[0]
	if !entry.Status.set {
		return AddPackageResult{}, ErrAmbiguous
	}
	switch entry.Status.value {
	case http.StatusOK, http.StatusAlreadyReported:
		if !entry.PackageID.set || entry.CarrierID == "" ||
			!validBranchField(entry.CarrierID, identifierLimit) ||
			!validLabelURL(client, entry.LabelURL) {
			return AddPackageResult{}, ErrAmbiguous
		}
		return AddPackageResult{
			PackageID: entry.PackageID.value,
			CarrierID: entry.CarrierID,
			LabelURL:  entry.LabelURL,
		}, nil
	case http.StatusUpgradeRequired, http.StatusServiceUnavailable:
		return AddPackageResult{}, &TransientError{}
	case http.StatusBadRequest,
		http.StatusForbidden,
		http.StatusNotFound,
		http.StatusMethodNotAllowed,
		http.StatusNotAcceptable,
		http.StatusConflict,
		http.StatusRequestEntityTooLarge,
		http.StatusLocked,
		http.StatusNotImplemented:
		return AddPackageResult{}, ErrRejected
	default:
		return AddPackageResult{}, ErrAmbiguous
	}
}

// Overview calls the OVERVIEW method, which lists the packages of a carrier
// that have not yet been closed by ORDER. matchEID names the single entry
// whose integrity is required for reconciliation: a malformed entry with a
// different EID is skipped, while a malformed matching entry fails the call.
// A missing or null package list returns ErrInvalidResponse.
// The call is read-only, so Config.RetryPolicy applies to it.
func (client *Client) Overview(
	ctx context.Context,
	carrierCode carrier.Code,
	matchEID string,
) ([]OverviewPackage, error) {
	if client == nil || client.client == nil ||
		!carrierCode.Valid() {
		return nil, ErrInvalidRequest
	}
	return retryRead(client, ctx, func(ctx context.Context) ([]OverviewPackage, error) {
		return client.overview(ctx, carrierCode, matchEID)
	})
}

func (client *Client) overview(
	ctx context.Context,
	carrierCode carrier.Code,
	matchEID string,
) ([]OverviewPackage, error) {
	response, err := client.request(ctx, http.MethodGet, "/"+string(carrierCode)+"/overview", nil)
	if err != nil {
		return nil, dispatchError(err)
	}
	defer response.Body.Close()
	statusCode := response.StatusCode
	if statusCode == http.StatusTooManyRequests {
		return nil, transientError(response)
	}
	if statusCode >= http.StatusInternalServerError {
		return nil, &TransientError{}
	}
	if statusCode != http.StatusOK || !isJSONResponse(response) {
		if statusCode >= http.StatusBadRequest && statusCode < http.StatusInternalServerError {
			return nil, ErrRejected
		}
		return nil, ErrInvalidResponse
	}
	var result overviewResponse
	decodeErr := client.decodeResponse(ctx, response, &result)
	if errors.Is(decodeErr, errResponseRead) {
		return nil, ErrAmbiguous
	}
	if decodeErr != nil {
		return nil, ErrInvalidResponse
	}
	if statusErr := topLevelStatusError(result.Status); statusErr != nil {
		return nil, statusErr
	}
	if result.Packages == nil {
		return nil, ErrInvalidResponse
	}
	packages := make([]OverviewPackage, 0, len(result.Packages))
	for _, entry := range result.Packages {
		valid := entry.EID != "" && entry.PackageID.set && entry.CarrierID != "" &&
			validBranchField(entry.CarrierID, identifierLimit) &&
			validLabelURL(client, entry.LabelURL)
		if !valid {
			if entry.EID == matchEID {
				return nil, ErrInvalidResponse
			}
			continue
		}
		packages = append(packages, OverviewPackage{
			EID:       entry.EID,
			PackageID: entry.PackageID.value,
			CarrierID: entry.CarrierID,
			LabelURL:  entry.LabelURL,
		})
	}
	return packages, nil
}

// Labels asks for a fresh aggregate label URL of one package that has not
// entered ORDER yet. The lookup is read-only, so Config.RetryPolicy applies
// to it.
func (client *Client) Labels(
	ctx context.Context,
	carrierCode carrier.Code,
	packageID string,
) (string, error) {
	if client == nil || client.client == nil ||
		!carrierCode.Valid() ||
		!validPackageID(packageID) {
		return "", ErrInvalidRequest
	}
	return retryRead(client, ctx, func(ctx context.Context) (string, error) {
		return client.labelsURL(ctx, carrierCode, []string{packageID})
	})
}

// DownloadBatchLabels requests fresh labels of one or more packages that have
// not entered ORDER yet and downloads them in one step. A single package id
// returns a PDF or ZPL body; several package ids return a ZIP archive. The
// request accepts at most labelsPackageLimit package ids. The label URL must
// pass the client label allowlist, and the body is read once with the fixed
// label byte limit. The returned body is a copy owned by the caller. The
// lookup and the download are read-only, so Config.RetryPolicy applies to the
// call.
func (client *Client) DownloadBatchLabels(
	ctx context.Context,
	carrierCode carrier.Code,
	packageIDs []string,
) ([]byte, string, error) {
	if client == nil || client.client == nil {
		return nil, "", ErrInvalidRequest
	}
	result, err := retryRead(client, ctx, func(ctx context.Context) (labelBody, error) {
		return client.downloadBatchLabels(ctx, carrierCode, packageIDs)
	})
	if err != nil {
		return nil, "", err
	}
	return result.body, result.mediaType, nil
}

// DownloadBatchLabelsTo requests fresh labels of one or more packages that
// have not entered ORDER yet and streams them to the writer. It returns the
// validated media type: application/pdf or application/zpl for a single
// package id, application/zip for several package ids. The same safety checks
// as DownloadBatchLabels apply: the label host allowlist, the declared media
// type, the matching magic prefix and the fixed 4 MiB label limit. The prefix
// is validated before the first byte reaches the writer, but a cap violation
// or a mid-stream failure can leave partial output, so callers that need
// all-or-nothing output must use DownloadBatchLabels. The lookup and the
// download are read-only, and Config.RetryPolicy retries them only while no
// byte has reached the writer.
func (client *Client) DownloadBatchLabelsTo(
	ctx context.Context,
	carrierCode carrier.Code,
	packageIDs []string,
	w io.Writer,
) (string, error) {
	if client == nil || client.client == nil || w == nil {
		return "", ErrInvalidRequest
	}
	return client.retryStream(ctx, w, func(ctx context.Context, writer io.Writer) (string, error) {
		labelURL, multiple, err := client.batchLabelURL(ctx, carrierCode, packageIDs)
		if err != nil {
			return "", err
		}
		return client.streamLabelBody(ctx, labelURL, multiple, writer)
	})
}

func (client *Client) downloadBatchLabels(
	ctx context.Context,
	carrierCode carrier.Code,
	packageIDs []string,
) (labelBody, error) {
	labelURL, multiple, err := client.batchLabelURL(ctx, carrierCode, packageIDs)
	if err != nil {
		return labelBody{}, err
	}
	return client.fetchLabelBody(ctx, labelURL, multiple)
}

func (client *Client) batchLabelURL(
	ctx context.Context,
	carrierCode carrier.Code,
	packageIDs []string,
) (string, bool, error) {
	if !carrierCode.Valid() ||
		len(packageIDs) == 0 || len(packageIDs) > labelsPackageLimit {
		return "", false, ErrInvalidRequest
	}
	for _, packageID := range packageIDs {
		if !validPackageID(packageID) {
			return "", false, ErrInvalidRequest
		}
	}
	labelURL, err := client.labelsURL(ctx, carrierCode, packageIDs)
	return labelURL, len(packageIDs) > 1, err
}

func (client *Client) labelsURL(
	ctx context.Context,
	carrierCode carrier.Code,
	packageIDs []string,
) (string, error) {
	response, err := client.request(
		ctx, http.MethodPost, "/"+string(carrierCode)+"/labels",
		map[string]any{fieldPackageIDs: packageIDs},
	)
	if err != nil {
		return "", &TransientError{}
	}
	defer response.Body.Close()
	if lookupErr := labelLookupResponseError(response); lookupErr != nil {
		return "", lookupErr
	}
	var result labelsResponse
	decodeErr := client.decodeResponse(ctx, response, &result)
	if errors.Is(decodeErr, errResponseRead) {
		return "", &TransientError{}
	}
	if decodeErr != nil || len(result.Status) == 0 {
		return "", ErrInvalidResponse
	}
	if statusErr := topLevelStatusError(result.Status); statusErr != nil {
		return "", statusErr
	}
	if !validLabelURL(client, result.LabelsURL) {
		return "", ErrInvalidResponse
	}
	return result.LabelsURL, nil
}

// OrderViewLabels retrieves the label URL of an already closed ORDER. The
// returned URL is accepted only when the response confirms both the requested
// order id and the membership of the requested package id. The call is
// read-only, so Config.RetryPolicy applies to it.
func (client *Client) OrderViewLabels(
	ctx context.Context,
	carrierCode carrier.Code,
	orderID string,
	packageID string,
) (string, error) {
	if client == nil || client.client == nil ||
		!carrierCode.Valid() ||
		!validPackageID(orderID) ||
		!validPackageID(packageID) {
		return "", ErrInvalidRequest
	}
	return retryRead(client, ctx, func(ctx context.Context) (string, error) {
		return client.orderViewLabels(ctx, carrierCode, orderID, packageID)
	})
}

func (client *Client) orderViewLabels(
	ctx context.Context,
	carrierCode carrier.Code,
	orderID string,
	packageID string,
) (string, error) {
	response, err := client.request(
		ctx, http.MethodGet, "/"+string(carrierCode)+"/orderview/"+url.PathEscape(orderID), nil,
	)
	if err != nil {
		return "", &TransientError{}
	}
	defer response.Body.Close()
	if lookupErr := labelLookupResponseError(response); lookupErr != nil {
		return "", lookupErr
	}
	var result orderViewResponse
	decodeErr := client.decodeResponse(ctx, response, &result)
	if errors.Is(decodeErr, errResponseRead) {
		return "", &TransientError{}
	}
	if decodeErr != nil {
		return "", ErrInvalidResponse
	}
	if statusErr := topLevelStatusError(result.Status); statusErr != nil {
		return "", statusErr
	}
	member := false
	for _, candidate := range result.PackageIDs {
		if candidate.set && candidate.value == packageID {
			member = true
			break
		}
	}
	if result.OrderID != orderID || !member ||
		!validLabelURL(client, result.LabelsURL) {
		return "", ErrInvalidResponse
	}
	return result.LabelsURL, nil
}

func labelLookupResponseError(response *http.Response) error {
	statusCode := response.StatusCode
	if statusCode == http.StatusTooManyRequests {
		return transientError(response)
	}
	if statusCode >= http.StatusInternalServerError {
		return &TransientError{}
	}
	if statusCode != http.StatusOK || !isJSONResponse(response) {
		if statusCode >= http.StatusBadRequest && statusCode < http.StatusInternalServerError {
			return ErrRejected
		}
		return ErrInvalidResponse
	}
	return nil
}

// DownloadLabel fetches a provider label URL server-to-server. The body is
// read once with a hard byte limit and validated against the declared label
// media type. The URL host must pass the client label allowlist. The returned
// body is a copy owned by the caller. The fetch is read-only, so
// Config.RetryPolicy applies to it.
func (client *Client) DownloadLabel(
	ctx context.Context,
	labelURL string,
) ([]byte, string, error) {
	if client == nil || client.client == nil {
		return nil, "", ErrInvalidRequest
	}
	result, err := retryRead(client, ctx, func(ctx context.Context) (labelBody, error) {
		return client.fetchLabelBody(ctx, labelURL, false)
	})
	if err != nil {
		return nil, "", err
	}
	return result.body, result.mediaType, nil
}

// DownloadLabelTo fetches a provider label URL server-to-server and streams
// the body to the writer. The same safety checks as DownloadLabel apply: the
// URL host must pass the client label allowlist, the declared media type must
// be application/pdf or application/zpl, the body must start with the
// matching magic prefix, the body is limited to the fixed 4 MiB label limit,
// and a failure is classified like the buffered call. The prefix is validated
// before the first byte reaches the writer, but a cap violation or a
// mid-stream failure can leave partial output, so callers that need
// all-or-nothing output must use DownloadLabel. An error returned by the
// writer is returned unchanged. The fetch is read-only, and
// Config.RetryPolicy retries it only while no byte has reached the writer.
func (client *Client) DownloadLabelTo(ctx context.Context, labelURL string, w io.Writer) error {
	if client == nil || client.client == nil || w == nil {
		return ErrInvalidRequest
	}
	_, err := client.retryStream(ctx, w, func(ctx context.Context, writer io.Writer) (string, error) {
		return client.streamLabelBody(ctx, labelURL, false, writer)
	})
	return err
}

func (client *Client) fetchLabelBody(
	ctx context.Context,
	labelURL string,
	multiple bool,
) (labelBody, error) {
	response, mediaType, err := client.openLabelBody(ctx, labelURL)
	if err != nil {
		return labelBody{}, err
	}
	defer response.Body.Close()
	body, err := readResponseBody(ctx, response.Body, labelResponseLimit)
	if err != nil {
		if errors.Is(err, errResponseLimit) {
			return labelBody{}, ErrInvalidResponse
		}
		return labelBody{}, &TransientError{}
	}
	if len(body) == 0 || !validLabelBody(mediaType, body, multiple) {
		return labelBody{}, ErrInvalidResponse
	}
	return labelBody{body: append([]byte(nil), body...), mediaType: mediaType}, nil
}

func (client *Client) streamLabelBody(
	ctx context.Context,
	labelURL string,
	multiple bool,
	w io.Writer,
) (string, error) {
	response, mediaType, err := client.openLabelBody(ctx, labelURL)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	prefix, ok := labelPrefix(mediaType, multiple)
	if !ok {
		return "", ErrInvalidResponse
	}
	if _, err = writeLabelBytes(ctx, response.Body, w, prefix); err != nil {
		switch {
		case errors.Is(err, errResponseLimit):
			return "", ErrInvalidResponse
		case errors.Is(err, errResponseRead):
			return "", &TransientError{}
		default:
			return "", err
		}
	}
	return mediaType, nil
}

func (client *Client) openLabelBody(
	ctx context.Context,
	labelURL string,
) (*http.Response, string, error) {
	if !validLabelURL(client, labelURL) {
		return nil, "", ErrInvalidRequest
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, labelURL, nil)
	if err != nil {
		return nil, "", ErrInvalidRequest
	}
	response, err := client.client.Do(request)
	if err != nil {
		return nil, "", &TransientError{}
	}
	mediaType, err := labelResponseMediaType(response)
	if err != nil {
		response.Body.Close()
		return nil, "", err
	}
	return response, mediaType, nil
}

func labelResponseMediaType(response *http.Response) (string, error) {
	statusCode := response.StatusCode
	if statusCode == http.StatusTooManyRequests || statusCode >= http.StatusInternalServerError {
		return "", &TransientError{}
	}
	if statusCode != http.StatusOK {
		if statusCode >= http.StatusBadRequest && statusCode < http.StatusInternalServerError {
			return "", ErrRejected
		}
		return "", ErrInvalidResponse
	}
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil {
		return "", ErrInvalidResponse
	}
	return mediaType, nil
}

func writeLabelBytes(
	ctx context.Context,
	reader io.Reader,
	writer io.Writer,
	prefix string,
) (int64, error) {
	head := make([]byte, len(prefix))
	read := 0
	for read < len(head) {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return 0, errors.Join(errResponseRead, ctxErr)
		}
		count, readErr := reader.Read(head[read:])
		read += count
		if readErr == nil {
			continue
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return 0, errors.Join(errResponseRead, ctxErr)
		}
		if read < len(head) {
			if errors.Is(readErr, io.EOF) {
				return 0, ErrInvalidResponse
			}
			return 0, errors.Join(errResponseRead, readErr)
		}
		if !errors.Is(readErr, io.EOF) {
			return 0, errors.Join(errResponseRead, readErr)
		}
		break
	}
	if string(head) != prefix {
		return 0, ErrInvalidResponse
	}
	if _, err := writer.Write(head); err != nil {
		return 0, err
	}
	written := int64(len(head))
	buffer := make([]byte, readBufferSize)
	for {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return written, errors.Join(errResponseRead, ctxErr)
		}
		count, readErr := reader.Read(buffer)
		if count > 0 {
			if written+int64(count) > labelResponseLimit {
				return written, errResponseLimit
			}
			wrote, writeErr := writer.Write(buffer[:count])
			written += int64(wrote)
			if writeErr != nil {
				return written, writeErr
			}
			if wrote != count {
				return written, io.ErrShortWrite
			}
		}
		switch {
		case errors.Is(readErr, io.EOF):
			return written, nil
		case readErr != nil:
			if ctxErr := ctx.Err(); ctxErr != nil {
				return written, errors.Join(errResponseRead, ctxErr)
			}
			return written, errors.Join(errResponseRead, readErr)
		}
	}
}

func validLabelBody(mediaType string, body []byte, multiple bool) bool {
	prefix, ok := labelPrefix(mediaType, multiple)
	return ok && strings.HasPrefix(string(body), prefix)
}

func labelPrefix(mediaType string, multiple bool) (string, bool) {
	switch mediaType {
	case mimeTypePDF:
		return pdfMagicPrefix, !multiple
	case mimeTypeZPL:
		return zplMagicPrefix, !multiple
	case mimeTypeZIP:
		return zipMagicPrefix, multiple
	default:
		return "", false
	}
}

func validPackageID(packageID string) bool {
	return packageID != "" && validBranchField(packageID, identifierLimit)
}

func dispatchError(err error) error {
	if errors.Is(err, errAccountUnverified) {
		return ErrUnavailable
	}
	var dnsError *net.DNSError
	if errors.Is(err, syscall.ECONNREFUSED) || errors.As(err, &dnsError) {
		return ErrUnavailable
	}
	return ErrAmbiguous
}
