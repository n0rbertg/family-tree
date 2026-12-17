// The admin password's length rule, as the server has it (docs/API.md,
// "The admin password"): 15 to 256 characters, counted after Unicode
// normalisation. The server decides; this is for telling the administrator
// before the form is sent.
export const MIN_PASSWORD = 15;

/** The number of characters the server will count in a password. */
export function passwordLength(password: string): number {
  return [...password.normalize('NFC')].length;
}
