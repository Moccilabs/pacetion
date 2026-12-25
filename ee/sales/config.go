package sales

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/Moccilabs/pacetion/ee/billing"
)

// Config is what the product owner decides.
type Config struct {
	Provider billing.Provider
	// PrivateKeyFile signs the license keys. Only the process that runs jobs reads it.
	PrivateKeyFile string
	// A payment gets a license key when it is for exactly this. Price is in the smallest unit of
	// the currency.
	Product  string
	Price    int64
	Currency string
}

const (
	envSales    = "PACETION_SALES"
	envProvider = "PACETION_SALES_PROVIDER"
	envSecret   = "PACETION_SALES_WEBHOOK_SECRET"
	envKeyFile  = "PACETION_SALES_PRIVATE_KEY_FILE"
	envProduct  = "PACETION_SALES_PRODUCT"
	envPrice    = "PACETION_SALES_PRICE"
	envCurrency = "PACETION_SALES_CURRENCY"
)

var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

// LoadConfig returns nil unless the sales mode is on. The error names every problem. sendsEmail
// tells whether the installation has a mail server.
func LoadConfig(getenv func(string) string, sendsEmail bool) (*Config, error) {
	if getenv == nil {
		return nil, nil
	}
	read := func(name string) string { return strings.TrimSpace(getenv(name)) }
	if read(envSales) == "" {
		return nil, nil
	}
	on, err := strconv.ParseBool(read(envSales))
	if err != nil {
		return nil, errors.New(envSales + " must be true or false")
	}
	if !on {
		return nil, nil
	}

	var problems []string
	provider, err := billing.Open(read(envProvider), read(envSecret))
	if err != nil {
		problems = append(problems, envProvider+": "+err.Error())
	}
	cfg := &Config{Provider: provider, PrivateKeyFile: read(envKeyFile), Product: read(envProduct), Currency: read(envCurrency)}
	for _, name := range []string{envSecret, envKeyFile, envProduct} {
		if read(name) == "" {
			problems = append(problems, name+" is missing")
		}
	}
	if cfg.Price, err = strconv.ParseInt(read(envPrice), 10, 64); err != nil || cfg.Price <= 0 {
		problems = append(problems, envPrice+" must be a whole number in the smallest unit of the currency, such as 49900 for 499.00 EUR")
	}
	if !currencyCode.MatchString(cfg.Currency) {
		problems = append(problems, envCurrency+" must be a code such as EUR")
	}
	if !sendsEmail {
		problems = append(problems, "PACETION_SMTP_URL is missing: buyers get their license key by email")
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("%s is on, but Pacetion cannot sell licenses: %s", envSales, strings.Join(problems, "; "))
	}
	return cfg, nil
}
