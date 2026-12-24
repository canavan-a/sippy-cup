// The web build keeps its sign-in in localStorage. The web app is normally
// served by the sippy-cup server itself, so its origin is the server's.
const KEY = 'sippycup.session.v1';

export async function loadToken(): Promise<string | null> {
  try {
    return localStorage.getItem(KEY);
  } catch {
    return null;
  }
}

export async function saveToken(token: string | null): Promise<void> {
  try {
    if (token) localStorage.setItem(KEY, token);
    else localStorage.removeItem(KEY);
  } catch {
    // private mode: the sign-in lasts this tab only
  }
}
