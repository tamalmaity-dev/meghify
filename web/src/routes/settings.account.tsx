import { useState } from "react";
import { createFileRoute } from "@tanstack/react-router";
import { toast } from "sonner";
import { useChangePassword, useSession } from "@/lib/session";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input, Label } from "@/components/ui/input";

function AccountPage() {
  const { user } = useSession();
  const changePassword = useChangePassword();
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [confirm, setConfirm] = useState("");

  const submit = () => {
    if (next !== confirm) {
      toast.error("New passwords do not match");
      return;
    }
    changePassword.mutate(
      { currentPassword: current, newPassword: next },
      {
        onSuccess: () => {
          toast.success("Password updated. Other sessions were signed out.");
          setCurrent("");
          setNext("");
          setConfirm("");
        },
        onError: (error) => toast.error(error.message),
      },
    );
  };

  return (
    <div className="space-y-3">
      <Card>
        <CardHeader>
          <CardTitle>Account</CardTitle>
        </CardHeader>
        <CardContent className="space-y-2 text-[12px]">
          <div className="flex items-baseline justify-between gap-4">
            <span className="text-muted">Email</span>
            <span className="font-mono text-ink">{user?.email}</span>
          </div>
          <div className="flex items-baseline justify-between gap-4">
            <span className="text-muted">Role</span>
            <span className="font-mono text-ink">{user?.role}</span>
          </div>
          <div className="flex items-baseline justify-between gap-4">
            <span className="text-muted">Two-factor</span>
            <span className="font-mono text-ink">{user?.totpEnabled ? "enabled" : "off"}</span>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Change password</CardTitle>
        </CardHeader>
        <CardContent className="space-y-3">
          <div>
            <Label htmlFor="current-password">Current password</Label>
            <Input
              id="current-password"
              type="password"
              value={current}
              onChange={(event) => setCurrent(event.target.value)}
            />
          </div>
          <div>
            <Label htmlFor="new-password">New password</Label>
            <Input
              id="new-password"
              type="password"
              value={next}
              onChange={(event) => setNext(event.target.value)}
            />
          </div>
          <div>
            <Label htmlFor="confirm-password">Confirm new password</Label>
            <Input
              id="confirm-password"
              type="password"
              value={confirm}
              onChange={(event) => setConfirm(event.target.value)}
            />
          </div>
          <Button
            variant="primary"
            disabled={!current || !next || changePassword.isPending}
            onClick={submit}
          >
            Update password
          </Button>
        </CardContent>
      </Card>
    </div>
  );
}

export const Route = createFileRoute("/settings/account")({
  component: AccountPage,
});
