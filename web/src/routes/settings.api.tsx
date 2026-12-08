import { useState } from "react";
import { Copy } from "lucide-react";
import { createFileRoute } from "@tanstack/react-router";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input, Label } from "@/components/ui/input";

async function copyText(value: string, label: string) {
  try {
    await navigator.clipboard.writeText(value);
    toast.success(`${label} copied`);
  } catch {
    toast.error("Clipboard is unavailable. Select the value and copy it manually.");
  }
}

function ApiAccessPage() {
  const [issuedToken, setIssuedToken] = useState("");

  const createToken = async () => {
    try {
      const result = await api.post<{ token: string }>("/tokens", {
        name: "pipeline",
        scopes: ["read", "write", "deploy"],
      });
      setIssuedToken(result.token);
      await copyText(result.token, "Token");
    } catch (error) {
      toast.error(error instanceof Error ? error.message : "Could not create token");
    }
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>API access</CardTitle>
      </CardHeader>
      <CardContent className="space-y-3">
        <p className="text-[11.5px] text-muted">
          Issue a scoped token to automate deployments from a pipeline. Tokens are shown
          once and stored only as a hash.
        </p>
        <Button variant="neutral" onClick={createToken}>
          <Copy className="h-4 w-4" />
          Create token
        </Button>
        {issuedToken && (
          <div>
            <Label>New token (copy it now)</Label>
            <div className="flex gap-2">
              <Input readOnly value={issuedToken} className="font-mono" />
              <Button variant="neutral" onClick={() => copyText(issuedToken, "Token")} title="Copy token">
                <Copy className="h-4 w-4" />
              </Button>
            </div>
          </div>
        )}
      </CardContent>
    </Card>
  );
}

export const Route = createFileRoute("/settings/api")({
  component: ApiAccessPage,
});
