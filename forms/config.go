package forms

import (
	"time"

	"github.com/panniercms/pannier/internal/audit"
	internalforms "github.com/panniercms/pannier/internal/forms"
)

// Config sets how forms take submissions (ADR 0034), as pannier's
// Config.Forms. Every field has a default; the zero value is ready for
// production.
type Config struct {
	// Origins, when set, refuses a submission from a browser whose Origin
	// header is not in the list, such as "https://www.example.com", so
	// another site cannot post your form. It stops browsers only: a script
	// can send any Origin.
	Origins []string
	// RateLimits change the limits on submissions. Zero fields keep the
	// defaults; a negative field turns that limit off.
	RateLimits RateLimits
	// MaxBody is the largest submission, in bytes. It defaults to
	// DefaultMaxBody, 64 KiB.
	MaxBody int64
	// IPs is how much of a visitor's IP address a submission keeps:
	// audit.IPTruncated (the default: IPv4 to /24, IPv6 to /48),
	// audit.IPFull or audit.IPOff.
	IPs audit.IPMode
	// SpamRetention is how long a submission kept as spam stays, so a real
	// message caught by mistake can be found and released. It defaults to
	// 30 days.
	SpamRetention time.Duration
	// Messages add or override the messages visitors see, by locale code
	// and key (see DefaultMessages).
	Messages Messages
	// Path is where the site's own pages post forms, in the web group, as
	// Path/{slug}. It defaults to DefaultPath, /forms.
	Path string
	// Captcha is the captcha provider forms may ask for (ADR 0034, phase
	// 3): Turnstile, HCaptcha, ReCAPTCHA or one of the application's own.
	// Nil, the default, has none: the admin hides a form's captcha box
	// and nothing talks to a third party. A built-in provider's empty
	// site key and secret are read from the environment, such as
	// TURNSTILE_SITE_KEY and TURNSTILE_SECRET; without them there is no
	// captcha, and pannier:doctor says so. See docs/forms.md.
	//
	//	Forms: forms.Config{Captcha: forms.Turnstile{}},
	Captcha CaptchaProvider
	// Disk names the Laravel Go disk that keeps the files visitors send
	// with forms (ADR 0034, phase 4). It defaults to DefaultDisk, local,
	// which serves no file without a signature. Pannier refuses to start
	// with a disk that is public: missing, the media disk, a LocalDisk
	// with Public, a CloudDisk or S3Disk with a URL, or a ReadThroughDisk
	// over one of those. Every download goes through Pannier's permission
	// check and the audit log.
	Disk string
	// MaxFileSize is the largest file a file field may take, in bytes:
	// a field's own largest file is at most this. It defaults to
	// DefaultMaxFileSize, 20 MiB.
	MaxFileSize int64
	// MaxUpload is the most bytes of files one submission may send. It
	// defaults to DefaultMaxUpload, 25 MiB, and must be at least
	// MaxFileSize.
	MaxUpload int64
}

// RateLimits are the limits on submissions (ADR 0034, section 4).
type RateLimits struct {
	// PerAddressMinute and PerAddressHour limit one IP address's
	// submissions to one form: 5 a minute and 30 an hour by default.
	PerAddressMinute int
	PerAddressHour   int
	// PerFormHour limits one form's submissions from every address
	// together: 300 an hour by default.
	PerFormHour int
	// AddressHour limits one IP address's submissions to every form
	// together: 60 an hour by default.
	AddressHour int
	// ConfirmationsPerAddressHour limits the confirmations sent to one
	// address, from every form: 3 an hour by default.
	ConfirmationsPerAddressHour int
	// ConfirmationsPerFormHour limits the confirmations one form sends: 100
	// an hour by default. A confirmation over a limit is not sent; the
	// submission is kept and shows it as not sent.
	ConfirmationsPerFormHour int
	// FileBytesPerFormDay limits the bytes of files one form stores in a
	// day, so a flood cannot fill the disk: 1 GiB by default. A submission
	// over it is refused on its file field.
	FileBytesPerFormDay int64
}

// The defaults of Config.
const (
	DefaultMaxBody = 64 << 10
	DefaultPath    = "/forms"
	// DefaultDisk is Laravel Go's private disk, storage/app/private.
	DefaultDisk                = "local"
	DefaultMaxFileSize         = internalforms.DefaultMaxFileSize
	DefaultMaxUpload           = internalforms.DefaultMaxUpload
	DefaultFileBytesPerFormDay = internalforms.DefaultFileBytesPerFormDay
)
