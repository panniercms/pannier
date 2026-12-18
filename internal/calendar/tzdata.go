package calendar

// Imported calendars name their zones (TZID), and a server image without a
// zoneinfo database, such as a slim container, would read every one as
// unknown. The standard library's copy is embedded instead (about 450 KB);
// a system database, when present, still takes precedence.
import _ "time/tzdata"
