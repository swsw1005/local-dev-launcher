# Local profile editor

## Purpose and scope

Give developers a visual equivalent of a run configuration for projects that
already use LDR. The first iteration creates and edits profiles; execution and
logs remain available through existing CLI commands.

## Flow and layout

- A workspace sidebar lists profiles and offers a new-profile action.
- Quick start suggests discovered Spring Boot application, Java test, and Node
  start/dev/test tasks. Choosing one prefills a new profile; it never writes a
  profile until the user saves it.
- The editor groups configuration into general settings, environment, and
  arguments. Task IDs remain visible to disambiguate similar task names.
- Environment values start masked; the user can reveal an individual value.
- Unsaved changes prompt before switching profiles. LDR serializes its own
  profile writes and detects changes present when saving begins; concurrent
  writes by external editors cannot be guaranteed safe.
- Profiles containing empty or multiline arguments or environment-file paths,
  or multiline environment values, cannot be edited here; use a text editor for these values.
- A missing base task is labeled and must be replaced before saving.

The dark palette, quiet borders, system typography, and green action color suit a
long-lived developer tool. Labels, keyboard focus, status feedback, and a
stacked narrow layout are part of the design.

## Local service

`ldr ui` serves embedded static files on a random IPv4 loopback port. A fresh
session token is placed in the URL fragment, moved into browser session storage,
and required on API requests. The server validates the Host and request Origin,
uses a restrictive content security policy, and exits when the CLI stops.
Profiles are stored in the existing project directory and the editor shares the
existing discovery and profile logic.

Saving rewrites the supported profile fields; hand-written comments and unknown
fields are not preserved. Environment values are masked visually but remain
plain text on disk. The editor does not expose process execution or log APIs.
