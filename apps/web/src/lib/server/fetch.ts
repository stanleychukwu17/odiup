import { getCookie } from "@tanstack/react-start/server";

/**
 * A wrapper around the native fetch API that automatically extracts the client's IP address
 * from the `client_ip` cookie and appends it to the `X-Forwarded-For` header.
 */
export async function apiFetch(
  input: string | URL | Request,
  init?: RequestInit
): Promise<Response> {
  const clientIp = getCookie("client_ip");
  const accessToken = getCookie("access_token");

  const headers = new Headers(init?.headers);

  if (clientIp) {
    headers.set("X-Forwarded-For", clientIp);
  }

  if (accessToken) {
    headers.set("Authorization", `Bearer ${accessToken}`);
  }

  const requestInit: RequestInit = {
    ...init,
    headers,
  };

  return fetch(input, requestInit);
}
