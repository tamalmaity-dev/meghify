import { KeyRound } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import type { ServiceCredentials } from "@/lib/types";
import { errorText } from "./helpers";
import { CredentialRow, EndpointRow } from "./shared-rows";

export function ServiceCredentialsTab({
  isAdmin,
  revealed,
  onReveal,
  creds,
  isLoading,
  isError,
  error,
}: {
  isAdmin: boolean;
  revealed: boolean;
  onReveal: () => void;
  creds?: ServiceCredentials;
  isLoading: boolean;
  isError: boolean;
  error: unknown;
}) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>Credentials</CardTitle>
        <span className="text-[11px] text-faint">Generated when the service was created</span>
      </CardHeader>
      <CardContent className="space-y-3">
        {!isAdmin ? (
          <p className="text-[12px] text-muted">
            Viewing managed service credentials requires an administrator.
          </p>
        ) : !revealed ? (
          <div className="flex flex-wrap items-center justify-between gap-3">
            <p className="max-w-md text-[12px] leading-relaxed text-muted">
              Credentials are sealed at rest and only decrypted when viewed. Revealing them is
              recorded in the audit log.
            </p>
            <Button variant="primary" onClick={onReveal}>
              <KeyRound className="h-3.5 w-3.5" /> Reveal credentials
            </Button>
          </div>
        ) : isLoading ? (
          <p className="text-[12px] text-muted">Loading credentials...</p>
        ) : isError ? (
          <p className="text-[12px] text-danger">{errorText(error)}</p>
        ) : creds ? (
          <div className="space-y-3">
            {creds.kind === "appwrite" ? (
              <>
                <EndpointRow
                  label="Console URL"
                  value={creds.consoleUrl || creds.endpoint}
                  href={creds.consoleUrl || creds.endpoint}
                />
                <EndpointRow
                  label="API endpoint"
                  value={creds.apiUrl ?? ""}
                  href={creds.apiUrl}
                />
                <p className="rounded-lg border border-line/60 bg-recessed/35 px-3 py-2 text-[11.5px] leading-relaxed text-muted">
                  {creds.note ||
                    "Open the console to create the first administrator account and your first project."}
                </p>
              </>
            ) : creds.kind === "supabase" ? (
              <>
                <EndpointRow
                  label="Dashboard & API URL"
                  value={creds.dashboardUrl || creds.endpoint}
                  href={creds.dashboardUrl || creds.endpoint}
                />
                <div className="grid gap-2">
                  <CredentialRow label="Studio username" value={creds.username} />
                  <CredentialRow label="Studio password" value={creds.password} />
                  <CredentialRow label="Anon key" value={creds.anonKey} multiline />
                  <CredentialRow label="Service role key" value={creds.serviceRoleKey} multiline />
                  <CredentialRow label="JWT secret" value={creds.jwtSecret} multiline />
                  <CredentialRow label="Postgres password" value={creds.postgresPassword} />
                  <CredentialRow label="Environment snippet" value={creds.envSnippet} multiline />
                </div>
                {creds.note && (
                  <p className="rounded-lg border border-line/60 bg-recessed/35 px-3 py-2 text-[11.5px] leading-relaxed text-muted">
                    {creds.note}
                  </p>
                )}
              </>
            ) : (
              <>
                <EndpointRow
                  label="Dashboard & API URL"
                  value={creds.dashboardUrl || creds.endpoint}
                  href={creds.dashboardUrl || creds.endpoint}
                />
                <div className="grid gap-2">
                  <CredentialRow label="Admin email" value={creds.username} />
                  <CredentialRow label="Admin password" value={creds.password} />
                  {creds.postgresPassword && (
                    <CredentialRow label="Postgres password" value={creds.postgresPassword} />
                  )}
                </div>
                {creds.note && (
                  <p className="rounded-lg border border-line/60 bg-recessed/35 px-3 py-2 text-[11.5px] leading-relaxed text-muted">
                    {creds.note}
                  </p>
                )}
              </>
            )}
          </div>
        ) : null}
      </CardContent>
    </Card>
  );
}
