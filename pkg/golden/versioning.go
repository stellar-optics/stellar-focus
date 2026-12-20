package golden

import "fmt"

// Format versioning policy
//
// FormatVersion identifies the current golden file layout. A reader accepts
// the current version and exactly one version back (N-1), emitting a warning
// rather than failing, so that upgrading stellar-focus does not instantly
// break every fixture a project has on disk the moment the format changes.
// Anything older than N-1 is rejected with an error that points at
// `focus migrate`, because silently misreading an old layout is worse than
// refusing to.
//
// Before the Format field existed, a fixture file carried no "format" key at
// all, which unmarshals as the empty string. That absence is itself a
// version — legacyFormatVersion — and is the only predecessor FormatVersion
// has today, so it is the N-1 window's one member.
//
// Migrations are registered in the migrations table below, keyed by the
// version they read. Each entry upgrades a fixture by exactly one version;
// MigrateFixture walks the chain until the fixture reaches FormatVersion (or
// reports that it cannot, for a version with no migration path). The table
// has exactly one entry today, because FormatVersion has had exactly one
// predecessor — but the mechanism is what #510 asked for, not the entry
// count: a future format change registers one more Migration and the reader,
// the CLI, and the N-1 window all pick it up with no other code change.

// legacyFormatVersion is the implicit version of a fixture written before
// the Format field existed. It is not a real string anyone writes; it is
// simply what an absent "format" key unmarshals to.
const legacyFormatVersion = ""

// Migration upgrades a fixture from one format version to the next one.
type Migration struct {
	// From is the format version this migration reads.
	From string
	// To is the format version this migration writes. It must be a format
	// version the reader recognises, usually FormatVersion itself.
	To string
	// Describe is a short, human-readable summary of what the migration
	// does, shown by `focus migrate` and in --dry-run output.
	Describe string
	// Apply performs the upgrade in place. It must be idempotent: calling it
	// on a fixture already at To must be a safe no-op, since `focus migrate`
	// may be run more than once over a partially-migrated set of files.
	Apply func(f *Fixture)
}

// migrations is the registry of upgrades, keyed by the version they read.
// Registering a future migration here is the only change a new format
// version needs: the reader's N-1 window, MigrateFixture and `focus migrate`
// all walk this table rather than hard-coding version strings.
var migrations = []Migration{
	{
		From:     legacyFormatVersion,
		To:       FormatVersion,
		Describe: "stamp the format field introduced for focus/v1",
		Apply: func(f *Fixture) {
			f.Format = FormatVersion
		},
	},
}

// supportedFormatVersions is every version a reader will accept without
// migrating first: the current version, plus every version a registered
// migration reads from (the N-1 window).
func supportedFormatVersions() map[string]bool {
	supported := map[string]bool{FormatVersion: true}
	for _, m := range migrations {
		supported[m.From] = true
	}
	return supported
}

// IsSupportedFormatVersion reports whether a reader accepts format without
// migrating it first.
func IsSupportedFormatVersion(format string) bool {
	return supportedFormatVersions()[format]
}

// CheckFormatVersion reports an error when format is too old for a reader to
// accept, even with a warning. The current version and every version within
// the N-1 window return nil; anything else names `focus migrate` as the way
// forward.
func CheckFormatVersion(format string) error {
	if IsSupportedFormatVersion(format) {
		return nil
	}
	return fmt.Errorf(
		"unsupported fixture format %q (want %q or an older version this build still reads); "+
			"run `focus migrate` to upgrade it", format, FormatVersion)
}

// FormatVersionWarning returns a non-empty message when format is accepted
// only because it falls in the N-1 compatibility window, so a caller can
// surface it without failing the read. It returns "" for the current
// version.
func FormatVersionWarning(format string) string {
	if format == FormatVersion {
		return ""
	}
	if !IsSupportedFormatVersion(format) {
		return ""
	}
	name := format
	if name == legacyFormatVersion {
		name = "pre-versioning (no format field)"
	}
	return fmt.Sprintf(
		"fixture format %s is older than %s; reading it for now, but run `focus migrate` to upgrade it",
		name, FormatVersion)
}

// MigrateFixture upgrades f to FormatVersion in place, applying registered
// migrations in sequence. It reports whether f was changed, and an error
// naming the version it got stuck on when no migration reads that version.
//
// It is idempotent: calling it on a fixture already at FormatVersion returns
// changed=false and a nil error, so running `focus migrate` twice, or over a
// directory where some fixtures are already current, is always safe.
func MigrateFixture(f *Fixture) (changed bool, err error) {
	if f == nil {
		return false, fmt.Errorf("migrating a nil fixture")
	}
	for f.Format != FormatVersion {
		m, ok := migrationFor(f.Format)
		if !ok {
			return changed, fmt.Errorf(
				"no migration reads format %q; this fixture is too old for `focus migrate` in this build", f.Format)
		}
		m.Apply(f)
		changed = true
	}
	return changed, nil
}

// migrationFor finds the migration that reads format, if any.
func migrationFor(format string) (Migration, bool) {
	for _, m := range migrations {
		if m.From == format {
			return m, true
		}
	}
	return Migration{}, false
}
