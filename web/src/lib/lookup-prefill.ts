// One-shot handoff of a booking reference and guest email from checkout to the lookup page.
// sessionStorage keeps these values out of the URL (browser history, referrers, URL telemetry)
// and the entry is removed as soon as the lookup page reads it.
const KEY = "hotel.lookupPrefill";

export interface LookupPrefill {
  bookingReference: string;
  email: string;
}

export function storeLookupPrefill(value: LookupPrefill): void {
  try {
    window.sessionStorage.setItem(KEY, JSON.stringify(value));
  } catch {
    // Storage may be unavailable (privacy mode); the guest can type the details instead.
  }
}

export function takeLookupPrefill(): LookupPrefill | null {
  try {
    const raw = window.sessionStorage.getItem(KEY);
    window.sessionStorage.removeItem(KEY);
    if (!raw) return null;
    const v = JSON.parse(raw) as Partial<LookupPrefill>;
    if (typeof v.bookingReference === "string" && typeof v.email === "string") {
      return { bookingReference: v.bookingReference, email: v.email };
    }
  } catch {
    // Ignore malformed or unavailable storage.
  }
  return null;
}
