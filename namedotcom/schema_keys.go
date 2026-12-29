package namedotcom

// Schema attribute keys reused across the provider, resource and data source
// definitions. Kept here so goconst stays satisfied and renames stay cheap.
const (
	keyID                 = "id"
	keyDomainName         = "domain_name"
	keyHost               = "host"
	keyRecordType         = "record_type"
	keyAnswer             = "answer"
	keyPriority           = "priority"
	keyRecordID           = "record_id"
	keyKeyTag             = "key_tag"
	keyAlgorithm          = "algorithm"
	keyDigestType         = "digest_type"
	keyDigest             = "digest"
	keyNameservers        = "nameservers"
	keyDomains            = "domains"
	keyDomainNames        = "domain_names"
	keyLocked             = "locked"
	keyAutorenewEnabled   = "autorenew_enabled"
	keyPrivacyEnabled     = "privacy_enabled"
	keyCreateDate         = "create_date"
	keyExpireDate         = "expire_date"
	keyToken              = "token"
	keyUsername           = "username"
	keyRateLimitPerSecond = "rate_limit_per_second"
	keyRateLimitPerHour   = "rate_limit_per_hour"
	keyTimeout            = "timeout"
)

// descIDIsDomainName is the shared description for the computed id attribute of
// resources whose identifier is the domain name.
const descIDIsDomainName = "Resource identifier, equal to the domain name."

// descDomainName is the shared description for the domain_name attribute of the
// data sources.
const descDomainName = "DomainName is the punycode encoded value of the domain name."
