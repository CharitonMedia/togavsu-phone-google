/**
 * Google Calendar integration — staff portal copy.
 * Ported from intake/src/lib/google-calendar.ts.
 *
 * Exports:
 *   getServiceAccountToken()           — cached JWT token fetch
 *   createCalendarEvent(params)        — POST /events
 *   updateCalendarEvent(eventId, p)    — PATCH /events/{id}
 *   deleteCalendarEvent(eventId)       — DELETE /events/{id}; 404/410 treated as success
 */

import * as crypto from "node:crypto";
import * as fs from "node:fs";
import { todayIn, zonedDateIn } from "@/lib/format-datetime-core";
import { getFirmSettings, getFirmTimezoneSync } from "@/lib/firm-settings";

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

interface ServiceAccountKey {
  client_email: string;
  private_key: string;
  token_uri: string;
}

export interface CalendarEventParams {
  summary: string;
  description?: string;
  location?: string;
  startTime: string; // ISO 8601 or YYYY-MM-DD for all-day
  endTime: string;
  allDay?: boolean;
  // Reconciled from intake's google-calendar during the merge: the funnel
  // post-payment creates a "confirmed" event (vs a tentative hold).
  status?: "confirmed" | "tentative";
}

export interface AvailableSlot {
  date: string;          // YYYY-MM-DD
  startTime: string;     // ISO 8601
  endTime: string;       // ISO 8601
  durationMinutes: number;
  zoomOnly: boolean;
}

// ---------------------------------------------------------------------------
// Configuration
// ---------------------------------------------------------------------------

// The firm time zone setting (firm_settings.timezone), never a hardcoded zone.
const firmTz = () => getFirmTimezoneSync();
const WORK_START_HOUR = 9;
const WORK_END_HOUR = 16;

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

function base64url(input: Buffer | string): string {
  const buf = typeof input === "string" ? Buffer.from(input, "utf8") : input;
  return buf.toString("base64url");
}

function readServiceAccountKey(): ServiceAccountKey {
  const keyPath = process.env.GOOGLE_SERVICE_ACCOUNT_KEY;
  if (!keyPath) {
    throw new Error("GOOGLE_SERVICE_ACCOUNT_KEY environment variable is not set");
  }
  const raw = fs.readFileSync(keyPath, "utf8");
  return JSON.parse(raw) as ServiceAccountKey;
}

function getCalendarId(): string {
  const id = process.env.GOOGLE_CALENDAR_ID;
  if (!id) {
    throw new Error("GOOGLE_CALENDAR_ID environment variable is not set");
  }
  return id;
}

// ---------------------------------------------------------------------------
// Token cache
// ---------------------------------------------------------------------------

let cachedToken: { accessToken: string; expiresAt: number } | null = null;

// ---------------------------------------------------------------------------
// Public: token
// ---------------------------------------------------------------------------

export async function getServiceAccountToken(): Promise<string> {
  if (cachedToken && Date.now() < cachedToken.expiresAt - 5 * 60 * 1000) {
    return cachedToken.accessToken;
  }

  const sa = readServiceAccountKey();
  const now = Math.floor(Date.now() / 1000);

  const header = base64url(JSON.stringify({ alg: "RS256", typ: "JWT" }));
  const payload = base64url(
    JSON.stringify({
      iss: sa.client_email,
      scope: "https://www.googleapis.com/auth/calendar",
      aud: sa.token_uri || "https://oauth2.googleapis.com/token",
      iat: now,
      exp: now + 3600,
    }),
  );

  const signingInput = `${header}.${payload}`;
  const signature = crypto.sign(
    "RSA-SHA256",
    Buffer.from(signingInput, "utf8"),
    sa.private_key,
  );
  const jwt = `${signingInput}.${base64url(signature)}`;

  const tokenUri = sa.token_uri || "https://oauth2.googleapis.com/token";
  const res = await fetch(tokenUri, {
    method: "POST",
    headers: { "Content-Type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams({
      grant_type: "urn:ietf:params:oauth:grant-type:jwt-bearer",
      assertion: jwt,
    }),
  });

  if (!res.ok) {
    const text = await res.text();
    throw new Error(`Google token exchange failed (${res.status}): ${text}`);
  }

  const data = (await res.json()) as { access_token: string; expires_in: number };

  cachedToken = {
    accessToken: data.access_token,
    expiresAt: Date.now() + data.expires_in * 1000,
  };

  return cachedToken.accessToken;
}

// ---------------------------------------------------------------------------
// Build event body helper
// ---------------------------------------------------------------------------

function buildEventBody(params: CalendarEventParams): Record<string, unknown> {
  const body: Record<string, unknown> = {
    summary: params.summary,
    description: params.description ?? "",
    location: params.location ?? "",
  };

  if (params.allDay) {
    // All-day events use {date} not {dateTime}
    // startTime/endTime expected as YYYY-MM-DD
    body.start = { date: params.startTime };
    body.end = { date: params.endTime };
  } else {
    body.start = { dateTime: params.startTime, timeZone: firmTz() };
    body.end = { dateTime: params.endTime, timeZone: firmTz() };
  }

  if (params.status) {
    body.status = params.status;
  }

  return body;
}

// ---------------------------------------------------------------------------
// Public: create
// ---------------------------------------------------------------------------

export async function createCalendarEvent(
  params: CalendarEventParams,
): Promise<{ eventId: string; htmlLink: string }> {
  // DEV guard: never write to the real firm Google Calendar from the dev system.
  // The dev .env points GOOGLE_SERVICE_ACCOUNT_KEY at the live creds (read-only for
  // availability), so writes must be gated to avoid creating real firm events.
  if (process.env.CALENDAR_WRITES_DISABLED === "true") {
    const fakeId = `dev-noop-event-${params.startTime ?? ""}`;
    console.warn(`[DEV] CALENDAR_WRITES_DISABLED — skipping real calendar create (${fakeId})`);
    return { eventId: fakeId, htmlLink: "" };
  }

  const token = await getServiceAccountToken();
  const calendarId = encodeURIComponent(getCalendarId());

  const res = await fetch(
    `https://www.googleapis.com/calendar/v3/calendars/${calendarId}/events`,
    {
      method: "POST",
      headers: {
        Authorization: `Bearer ${token}`,
        "Content-Type": "application/json",
      },
      body: JSON.stringify(buildEventBody(params)),
    },
  );

  if (!res.ok) {
    const text = await res.text();
    throw new Error(`Google Calendar create event failed (${res.status}): ${text}`);
  }

  const data = (await res.json()) as { id: string; htmlLink: string };
  return { eventId: data.id, htmlLink: data.htmlLink };
}

// ---------------------------------------------------------------------------
// Public: update
// ---------------------------------------------------------------------------

export async function updateCalendarEvent(
  eventId: string,
  params: CalendarEventParams,
): Promise<void> {
  const token = await getServiceAccountToken();
  const calendarId = encodeURIComponent(getCalendarId());

  const res = await fetch(
    `https://www.googleapis.com/calendar/v3/calendars/${calendarId}/events/${encodeURIComponent(eventId)}`,
    {
      method: "PATCH",
      headers: {
        Authorization: `Bearer ${token}`,
        "Content-Type": "application/json",
      },
      body: JSON.stringify(buildEventBody(params)),
    },
  );

  if (!res.ok) {
    const text = await res.text();
    throw new Error(`Google Calendar update event failed (${res.status}): ${text}`);
  }
}

// ---------------------------------------------------------------------------
// Public: delete
// ---------------------------------------------------------------------------

export async function deleteCalendarEvent(eventId: string): Promise<void> {
  const token = await getServiceAccountToken();
  const calendarId = encodeURIComponent(getCalendarId());

  const res = await fetch(
    `https://www.googleapis.com/calendar/v3/calendars/${calendarId}/events/${encodeURIComponent(eventId)}`,
    {
      method: "DELETE",
      headers: { Authorization: `Bearer ${token}` },
    },
  );

  // 404 and 410 both mean "already gone" — treat as success
  if (res.status === 404 || res.status === 410 || res.status === 204) {
    return;
  }

  if (!res.ok) {
    const text = await res.text();
    throw new Error(`Google Calendar delete event failed (${res.status}): ${text}`);
  }
}

// ---------------------------------------------------------------------------
// Slot-availability helpers (private)
// ---------------------------------------------------------------------------

/** `hour`:00 on firm-zone day `dateStr`, as an instant. */
function centralTimeDate(dateStr: string, hour: number, tz: string = firmTz()): Date {
  return zonedDateIn(dateStr, hour, tz);
}

function extractSlots(
  gapStartMs: number,
  gapEndMs: number,
  durationMinutes: number,
  dateStr: string,
  zoomOnly: boolean,
  out: AvailableSlot[],
): void {
  const durationMs = durationMinutes * 60 * 1000;
  let slotStart = gapStartMs;

  const remainder = slotStart % (15 * 60 * 1000);
  if (remainder !== 0) {
    slotStart += 15 * 60 * 1000 - remainder;
  }

  while (slotStart + durationMs <= gapEndMs) {
    out.push({
      date: dateStr,
      startTime: new Date(slotStart).toISOString(),
      endTime: new Date(slotStart + durationMs).toISOString(),
      durationMinutes,
      zoomOnly,
    });
    slotStart += durationMs;
  }
}

// ---------------------------------------------------------------------------
// Public: getAvailableSlots
// ---------------------------------------------------------------------------

/**
 * Returns available appointment slots:
 *   standard  — from the 5th business day after today (four full business
 *               days between booking and consult) to now + 34 days, 30-minute slots
 *   emergency — now..4 days out, 60-minute slots
 *
 * Both tiers skip weekends and firm holidays (BUG-025).
 *
 * All-day "available for zoom" events mark zoomOnly=true.
 * Other all-day events block the entire date.
 * Slots are aligned to 15-minute grid boundaries.
 */
export interface SlotWindow {
  windowStart: Date;
  windowEnd: Date;
  /** Firm-zone "YYYY-MM-DD" of the first day the slot loop generates. */
  startDayStr: string;
  /** Firm-zone midnight of startDayStr — the earliest instant the loop can offer. */
  fetchStart: Date;
  fetchEnd: Date;
  slotDuration: number;
}

// ---------------------------------------------------------------------------
// Business days (BUG-025)
// ---------------------------------------------------------------------------

/** "YYYY-MM-DD" for a UTC date's calendar fields. */
function ymd(d: Date): string {
  return d.toISOString().slice(0, 10);
}

/** The nth (1-based) weekday `dow` of a month; n = -1 means the last one. */
function nthWeekday(year: number, month: number, dow: number, n: number): string {
  if (n > 0) {
    const first = new Date(Date.UTC(year, month, 1));
    return ymd(new Date(Date.UTC(year, month, 1 + ((dow - first.getUTCDay() + 7) % 7) + (n - 1) * 7)));
  }
  const last = new Date(Date.UTC(year, month + 1, 0));
  return ymd(new Date(Date.UTC(year, month, last.getUTCDate() - ((last.getUTCDay() - dow + 7) % 7))));
}

/** A fixed-date holiday moved to Friday/Monday when it falls on a weekend. */
function observed(year: number, month: number, day: number): string {
  const d = new Date(Date.UTC(year, month, day));
  const w = d.getUTCDay();
  if (w === 6) d.setUTCDate(day - 1);
  if (w === 0) d.setUTCDate(day + 1);
  return ymd(d);
}

/**
 * Firm holidays for a year: the 11 US federal holidays, observed dates.
 * ponytail: hardcoded federal list; move to firm_settings if Patrick wants to edit it.
 */
export function firmHolidays(year: number): Set<string> {
  return new Set([
    observed(year, 0, 1), // New Year's Day
    nthWeekday(year, 0, 1, 3), // Martin Luther King Jr. Day
    nthWeekday(year, 1, 1, 3), // Presidents' Day
    nthWeekday(year, 4, 1, -1), // Memorial Day
    observed(year, 5, 19), // Juneteenth
    observed(year, 6, 4), // Independence Day
    nthWeekday(year, 8, 1, 1), // Labor Day
    nthWeekday(year, 9, 1, 2), // Columbus Day
    observed(year, 10, 11), // Veterans Day
    nthWeekday(year, 10, 4, 4), // Thanksgiving
    observed(year, 11, 25), // Christmas
  ]);
}

/** Weekday and not a firm holiday. `dayStr` is a firm-zone "YYYY-MM-DD". */
export function isBusinessDay(dayStr: string): boolean {
  const d = new Date(`${dayStr}T12:00:00Z`);
  const w = d.getUTCDay();
  if (w === 0 || w === 6) return false;
  const y = d.getUTCFullYear();
  // Next year's New Year's Day can be observed on Dec 31 of this year.
  return !firmHolidays(y).has(dayStr) && !firmHolidays(y + 1).has(dayStr);
}

/**
 * Earliest standard consult day: four full business days must pass between the
 * booking day and the consult, so it is the 5th business day after `todayStr`.
 * Booked Thursday -> next Thursday (Patrick, 2026-10-05).
 */
export function earliestStandardDay(todayStr: string): string {
  const d = new Date(`${todayStr}T12:00:00Z`);
  let counted = 0;
  while (counted < 5) {
    d.setUTCDate(d.getUTCDate() + 1);
    if (isBusinessDay(ymd(d))) counted++;
  }
  return ymd(d);
}

/**
 * Window arithmetic for getAvailableSlots, split out so the evening case is
 * testable without a clock change or a live calendar (BUG-007 did the same).
 *
 * BUG-014: fetchStart used to be floored with setUTCHours while the slot loop
 * floored the same instant with setHours. Both Render-1 and Node resolve
 * America/Chicago, so from 19:00 Central onward `now + 4 days` fell on the next
 * UTC date and the event fetch began a full day AFTER the loop did. The first
 * day of the window was then generated against an empty busy list and every
 * work-hour slot read open — four confirmed consults landed on one 30-minute
 * slot on 2026-09-04. Both bounds now derive from the same firm-zone day string,
 * so the fetch window always covers the loop window whatever the process zone is.
 */
export function computeSlotWindow(
  priorityTier: "standard" | "emergency",
  now: Date,
  tz: string = firmTz(),
): SlotWindow {
  let windowStart: Date;
  let windowEnd: Date;
  let slotDuration: number;
  let startDayStr: string;

  if (priorityTier === "emergency") {
    windowStart = now;
    windowEnd = new Date(now);
    windowEnd.setUTCDate(windowEnd.getUTCDate() + 4);
    slotDuration = 60;
    startDayStr = todayIn(tz, now);
  } else {
    // BUG-025: business days, whole day. The old `now + 4 calendar days` let a
    // Thursday-evening booking take Monday morning.
    startDayStr = earliestStandardDay(todayIn(tz, now));
    windowStart = centralTimeDate(startDayStr, 0, tz);
    // Horizon unchanged at now + 34 days (VETERANS_STANDARD_WINDOW_DAYS mirrors it).
    windowEnd = new Date(now);
    windowEnd.setUTCDate(windowEnd.getUTCDate() + 34);
    slotDuration = 30;
  }

  const fetchStart = centralTimeDate(startDayStr, 0, tz);
  const fetchEnd = new Date(windowEnd);
  fetchEnd.setUTCDate(fetchEnd.getUTCDate() + 1);
  fetchEnd.setUTCHours(23, 59, 59, 999);

  return { windowStart, windowEnd, startDayStr, fetchStart, fetchEnd, slotDuration };
}

export async function getAvailableSlots(
  priorityTier: "standard" | "emergency",
  fromDate?: Date,
): Promise<AvailableSlot[]> {
  const now = fromDate ?? new Date();
  await getFirmSettings(); // warm the firm zone for the sync reads below

  const { windowEnd, startDayStr, fetchStart, fetchEnd, slotDuration } =
    computeSlotWindow(priorityTier, now);

  const events = await listEvents(fetchStart, fetchEnd);

  const allDayEvents: GoogleCalendarEventItem[] = [];
  const timedEvents: GoogleCalendarEventItem[] = [];

  for (const e of events) {
    if (e.start.date && !e.start.dateTime) {
      allDayEvents.push(e);
    } else {
      timedEvents.push(e);
    }
  }

  const blockedDates = new Set<string>();
  const zoomOnlyDates = new Set<string>();

  for (const e of allDayEvents) {
    if (!e.start.date || !e.end.date) continue;
    const summary = (e.summary ?? "").toLowerCase();
    const isZoomAvailable = summary.includes("available for zoom");

    const startDate = new Date(e.start.date + "T00:00:00Z");
    const endDate = new Date(e.end.date + "T00:00:00Z");
    const cursor = new Date(startDate);

    while (cursor < endDate) {
      const dateStr = cursor.toISOString().slice(0, 10);
      if (isZoomAvailable) {
        zoomOnlyDates.add(dateStr);
      } else {
        blockedDates.add(dateStr);
      }
      cursor.setUTCDate(cursor.getUTCDate() + 1);
    }
  }

  const busy: { start: number; end: number }[] = timedEvents
    .map((e) => ({
      start: new Date(e.start.dateTime ?? "").getTime(),
      end: new Date(e.end.dateTime ?? "").getTime(),
    }))
    .filter((b) => !isNaN(b.start) && !isNaN(b.end))
    .sort((a, b) => a.start - b.start);

  const slots: AvailableSlot[] = [];
  // Same firm-zone day string the fetch window was built from (BUG-014).
  // Walk firm-zone day strings, not process-zone Dates (isBusinessDay covers weekends).
  const nextDay = (d: string) => {
    const x = new Date(`${d}T12:00:00Z`);
    x.setUTCDate(x.getUTCDate() + 1);
    return x.toISOString().slice(0, 10);
  };
  for (let dayStr = startDayStr; centralTimeDate(dayStr, 0) <= windowEnd; dayStr = nextDay(dayStr)) {
    if (blockedDates.has(dayStr) || !isBusinessDay(dayStr)) continue;

    const isZoomOnly = zoomOnlyDates.has(dayStr);
    const workStart = centralTimeDate(dayStr, WORK_START_HOUR);
    const workEnd = centralTimeDate(dayStr, WORK_END_HOUR);

    if (workEnd.getTime() <= now.getTime()) continue;

    const effectiveStart = new Date(Math.max(workStart.getTime(), now.getTime()));
    const dayBusy = busy.filter(
      (b) => b.end > workStart.getTime() && b.start < workEnd.getTime(),
    );

    let cursor2 = effectiveStart.getTime();

    for (const b of dayBusy) {
      const gapEnd = Math.min(b.start, workEnd.getTime());
      extractSlots(cursor2, gapEnd, slotDuration, dayStr, isZoomOnly, slots);
      cursor2 = Math.max(cursor2, b.end);
    }

    extractSlots(cursor2, workEnd.getTime(), slotDuration, dayStr, isZoomOnly, slots);
  }

  return slots;
}

// ---------------------------------------------------------------------------
// Public: listEvents (READ-ONLY — used by available-dates.ts)
// ---------------------------------------------------------------------------

/** Shape of a Google Calendar event item as returned by the list endpoint. */
export interface GoogleCalendarEventItem {
  id?: string;
  status?: string;
  summary?: string;
  location?: string;
  start: { date?: string; dateTime?: string };
  end:   { date?: string; dateTime?: string };
}

/**
 * List calendar events in [timeMin, timeMax) — the busy spine for available-
 * dates computation. Returns all non-cancelled events (singleEvents expanded,
 * ordered by startTime, up to 2500 results).
 *
 * READ-ONLY: uses the service account token but does not create/modify/delete.
 */
export async function listEvents(
  timeMin: Date,
  timeMax: Date,
): Promise<GoogleCalendarEventItem[]> {
  const token = await getServiceAccountToken();
  const calendarId = encodeURIComponent(getCalendarId());

  const params = new URLSearchParams({
    timeMin: timeMin.toISOString(),
    timeMax: timeMax.toISOString(),
    singleEvents: "true",
    orderBy: "startTime",
    maxResults: "2500",
  });

  const res = await fetch(
    `https://www.googleapis.com/calendar/v3/calendars/${calendarId}/events?${params.toString()}`,
    { headers: { Authorization: `Bearer ${token}` } },
  );

  if (!res.ok) {
    const text = await res.text();
    throw new Error(`Google Calendar list events failed (${res.status}): ${text}`);
  }

  const data = (await res.json()) as { items?: GoogleCalendarEventItem[] };
  return (data.items ?? []).filter((e) => e.status !== "cancelled");
}
