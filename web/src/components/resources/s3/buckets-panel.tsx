import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Ban, Copy, Eye, HardDrive, KeyRound, Link2, Plus, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { api, formatBytes } from "@/lib/api";
import { cn } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label, Select, Textarea } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import type { Application, S3AccessKey, S3Bucket, S3Storage } from "@/lib/types";
import { ENGINE_LABELS, copyText, envSnippet, errorText, slug, type SecretReveal } from "./helpers";

export function BucketsPanel({ storage, isAdmin }: { storage: S3Storage; isAdmin: boolean }) {
  const queryClient = useQueryClient();
  const storageId = storage.id;
  const running = storage.status === "running";

  const bucketsQuery = useQuery({
    queryKey: ["s3-buckets", storageId],
    queryFn: () => api.get<S3Bucket[]>(`/s3-storages/${storageId}/buckets`),
  });
  const buckets = bucketsQuery.data ?? [];

  const appsQuery = useQuery({
    queryKey: ["applications"],
    queryFn: () => api.get<Application[]>("/applications"),
  });
  const envApps = (appsQuery.data ?? []).filter(
    (app) => app.environmentId === storage.environmentId,
  );
  const appName = (id?: string) =>
    id ? (envApps.find((app) => app.id === id)?.name ?? id.slice(0, 8)) : "â€”";

  const [selectedBucketId, setSelectedBucketId] = useState<string | null>(null);
  const selectedBucket =
    buckets.find((b) => b.id === selectedBucketId) ?? buckets[0] ?? null;

  const keysQuery = useQuery({
    queryKey: ["s3-keys", selectedBucket?.id ?? "none"],
    queryFn: () => api.get<S3AccessKey[]>(`/s3-storages/${storageId}/buckets/${selectedBucket?.id}/keys`),
    enabled: selectedBucket !== null,
  });
  const keys = keysQuery.data ?? [];

  const [bucketModalOpen, setBucketModalOpen] = useState(false);
  const [bucketSuffix, setBucketSuffix] = useState("uploads");
  const [keyModalOpen, setKeyModalOpen] = useState(false);
  const [keyForm, setKeyForm] = useState({
    name: "",
    applicationId: "",
    canRead: true,
    canWrite: true,
  });
  const [secretReveal, setSecretReveal] = useState<SecretReveal | null>(null);
  const [attachTarget, setAttachTarget] = useState<S3AccessKey | null>(null);
  const [attachAppId, setAttachAppId] = useState("");
  const [revokeTarget, setRevokeTarget] = useState<S3AccessKey | null>(null);
  const [deleteBucketTarget, setDeleteBucketTarget] = useState<S3Bucket | null>(null);
  const [forceDelete, setForceDelete] = useState(false);

  const invalidateBuckets = async () => {
    await queryClient.invalidateQueries({ queryKey: ["s3-buckets", storageId] });
  };
  const invalidateKeys = async () => {
    await queryClient.invalidateQueries({ queryKey: ["s3-keys"] });
    await invalidateBuckets();
  };

  const createBucket = useMutation({
    mutationFn: () =>
      api.post<S3Bucket>(`/s3-storages/${storageId}/buckets`, { suffix: bucketSuffix }),
    onSuccess: async (bucket) => {
      toast.success(`Bucket ${bucket.name} created`);
      setBucketModalOpen(false);
      setSelectedBucketId(bucket.id);
      await invalidateBuckets();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const deleteBucket = useMutation({
    mutationFn: (force: boolean) =>
      api.delete(
        `/s3-storages/${storageId}/buckets/${deleteBucketTarget?.id}${force ? "?force=1" : ""}`,
      ),
    onSuccess: async () => {
      toast.success("Bucket deleted");
      setDeleteBucketTarget(null);
      setForceDelete(false);
      setSelectedBucketId(null);
      await invalidateBuckets();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const createKey = useMutation({
    mutationFn: () =>
      api.post<S3AccessKey & { secret: string }>(
        `/s3-storages/${storageId}/buckets/${selectedBucket?.id}/keys`,
        {
          name: keyForm.name.trim(),
          applicationId: keyForm.applicationId || undefined,
          canRead: keyForm.canRead,
          canWrite: keyForm.canWrite,
        },
      ),
    onSuccess: async (created) => {
      setKeyModalOpen(false);
      setKeyForm({ name: "", applicationId: "", canRead: true, canWrite: true });
      setSecretReveal({
        bucketName: selectedBucket?.name ?? "",
        accessKeyId: created.accessKeyId,
        secret: created.secret,
      });
      await invalidateKeys();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const revealKey = useMutation({
    mutationFn: (key: S3AccessKey) =>
      api.get<{ accessKeyId: string; secret: string }>(`/s3-storages/${storageId}/keys/${key.id}/secret`),
    onSuccess: (result) =>
      setSecretReveal({
        bucketName: selectedBucket?.name ?? "",
        accessKeyId: result.accessKeyId,
        secret: result.secret,
      }),
    onError: (error) => toast.error(errorText(error)),
  });

  const revokeKey = useMutation({
    mutationFn: (key: S3AccessKey) => api.delete(`/s3-storages/${storageId}/keys/${key.id}`),
    onSuccess: async () => {
      toast.success("Access key revoked");
      setRevokeTarget(null);
      await invalidateKeys();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const attachKey = useMutation({
    mutationFn: (key: S3AccessKey) =>
      api.post(`/s3-storages/${storageId}/keys/${key.id}/attach`, { applicationId: attachAppId }),
    onSuccess: async () => {
      toast.success("S3 environment variables written to the application");
      setAttachTarget(null);
      await invalidateKeys();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const previewName = `${slug(storage.projectName ?? "project")}-${slug(storage.environmentName ?? "environment")}-${slug(bucketSuffix) || "uploads"}`;

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader>
          <CardTitle className="inline-flex items-center gap-2">
            <HardDrive className="h-4 w-4 text-muted" />
            Buckets
          </CardTitle>
          {isAdmin && (
            <Button
              variant="primary"
              size="sm"
              disabled={!running}
              title={running ? undefined : "Start the storage first"}
              onClick={() => {
                setBucketSuffix("uploads");
                setBucketModalOpen(true);
              }}
            >
              <Plus className="h-3.5 w-3.5" /> New bucket
            </Button>
          )}
        </CardHeader>
        <CardContent className="p-0">
          {bucketsQuery.isLoading ? (
            <p className="py-6 text-center text-[12px] text-muted">Loading bucketsâ€¦</p>
          ) : bucketsQuery.isError ? (
            <p className="m-4 rounded-lg border border-danger/25 bg-danger/10 px-3 py-4 text-center text-[12px] text-danger">
              {errorText(bucketsQuery.error)}
            </p>
          ) : buckets.length === 0 ? (
            <p className="px-4 py-6 text-center text-[12px] text-muted">
              No buckets yet. {isAdmin ? "Create one to start storing files for this environment." : ""}
            </p>
          ) : (
            <Table
              head={
                <>
                  <Th>Name</Th>
                  <Th>Size</Th>
                  <Th>Objects</Th>
                  <Th>Keys</Th>
                  <Th>Created</Th>
                  <Th align="right">Actions</Th>
                </>
              }
            >
              {buckets.map((bucket) => (
                <Tr key={bucket.id} onClick={() => setSelectedBucketId(bucket.id)}>
                  <Td>
                    <span
                      className={cn(
                        "font-mono text-[12.5px]",
                        selectedBucket?.id === bucket.id ? "font-semibold text-brand" : "text-ink",
                      )}
                    >
                      {bucket.name}
                    </span>
                  </Td>
                  <Td className="tabular-nums text-muted">
                    {bucket.bytes != null ? formatBytes(bucket.bytes) : "â€”"}
                  </Td>
                  <Td className="tabular-nums text-muted">{bucket.objects ?? "â€”"}</Td>
                  <Td className="tabular-nums text-muted">{bucket.keyCount}</Td>
                  <Td className="tabular-nums whitespace-nowrap text-muted">
                    {new Date(bucket.createdAt).toLocaleDateString()}
                  </Td>
                  <Td align="right">
                    {isAdmin && (
                      <Button
                        variant="ghost"
                        size="icon"
                        title="Delete bucket"
                        onClick={(event) => {
                          event.stopPropagation();
                          setForceDelete(false);
                          setDeleteBucketTarget(bucket);
                        }}
                      >
                        <Trash2 className="h-3.5 w-3.5 text-danger" />
                      </Button>
                    )}
                  </Td>
                </Tr>
              ))}
            </Table>
          )}
        </CardContent>
      </Card>

      {selectedBucket && (
        <Card>
          <CardHeader>
            <CardTitle className="inline-flex items-center gap-2">
              <KeyRound className="h-4 w-4 text-muted" />
              Access keys Â· <span className="font-mono text-[13px]">{selectedBucket.name}</span>
            </CardTitle>
            {isAdmin && (
              <Button
                variant="primary"
                size="sm"
                disabled={!running}
                title={running ? undefined : "Start the storage first"}
                onClick={() => setKeyModalOpen(true)}
              >
                <Plus className="h-3.5 w-3.5" /> New key
              </Button>
            )}
          </CardHeader>
          <CardContent className="p-0">
            {keysQuery.isLoading ? (
              <p className="py-6 text-center text-[12px] text-muted">Loading keysâ€¦</p>
            ) : keys.length === 0 ? (
              <p className="px-4 py-6 text-center text-[12px] text-muted">
                No access keys yet. Create one per application, then attach it to write the S3 env
                vars into that app.
              </p>
            ) : (
              <Table
                head={
                  <>
                    <Th>Name</Th>
                    <Th>Access key ID</Th>
                    <Th>Application</Th>
                    <Th>Permissions</Th>
                    <Th>Created</Th>
                    <Th align="right">Actions</Th>
                  </>
                }
              >
                {keys.map((key) => {
                  const revoked = Boolean(key.revokedAt);
                  return (
                    <Tr key={key.id}>
                      <Td className="text-ink">{key.name}</Td>
                      <Td className="font-mono text-[12px] text-muted">
                        <span title={key.accessKeyId}>{key.accessKeyId.slice(0, 12)}â€¦</span>
                      </Td>
                      <Td className="text-muted">{appName(key.applicationId)}</Td>
                      <Td>
                        <span className="flex gap-1">
                          {key.canRead && (
                            <span className="rounded-full bg-ok/15 px-2 py-0.5 text-[10.5px] font-medium text-ok">
                              Read
                            </span>
                          )}
                          {key.canWrite && (
                            <span className="rounded-full bg-brand/15 px-2 py-0.5 text-[10.5px] font-medium text-brand">
                              Write
                            </span>
                          )}
                          {revoked && (
                            <span className="rounded-full bg-danger/12 px-2 py-0.5 text-[10.5px] font-medium text-danger">
                              Revoked
                            </span>
                          )}
                        </span>
                      </Td>
                      <Td className="tabular-nums whitespace-nowrap text-muted">
                        {new Date(key.createdAt).toLocaleDateString()}
                      </Td>
                      <Td align="right">
                        {isAdmin && !revoked && (
                          <span className="inline-flex" onClick={(e) => e.stopPropagation()}>
                            <Button
                              variant="ghost"
                              size="icon"
                              title="Reveal secret"
                              onClick={() => revealKey.mutate(key)}
                            >
                              <Eye className="h-3.5 w-3.5" />
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon"
                              title="Attach to application (writes S3 env vars)"
                              onClick={() => {
                                setAttachTarget(key);
                                setAttachAppId(key.applicationId ?? envApps[0]?.id ?? "");
                              }}
                            >
                              <Link2 className="h-3.5 w-3.5" />
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon"
                              title="Revoke key"
                              onClick={() => setRevokeTarget(key)}
                            >
                              <Ban className="h-3.5 w-3.5 text-danger" />
                            </Button>
                          </span>
                        )}
                      </Td>
                    </Tr>
                  );
                })}
              </Table>
            )}
          </CardContent>
        </Card>
      )}

      <Modal
        open={bucketModalOpen}
        onClose={() => setBucketModalOpen(false)}
        title="New bucket"
        footer={
          <>
            <Button variant="neutral" onClick={() => setBucketModalOpen(false)} disabled={createBucket.isPending}>
              Cancel
            </Button>
            <Button loading={createBucket.isPending}
              variant="primary"
              disabled={createBucket.isPending || bucketSuffix.trim() === ""}
              onClick={() => createBucket.mutate()}
            >
              {createBucket.isPending ? "Creatingâ€¦" : "Create bucket"}
            </Button>
          </>
        }
      >
        <div className="space-y-2">
          <Label htmlFor="s3-bucket-suffix">Purpose (suffix)</Label>
          <Input
            id="s3-bucket-suffix"
            value={bucketSuffix}
            onChange={(event) => setBucketSuffix(event.target.value)}
            placeholder="uploads"
            className="font-mono"
            autoFocus
            spellCheck={false}
          />
          <p className="text-[11px] text-faint">
            Bucket name: <span className="font-mono text-muted">{previewName}</span> â€” on{" "}
            {ENGINE_LABELS[storage.engine] ?? storage.engine} in this storage.
          </p>
        </div>
      </Modal>

      <Modal
        open={keyModalOpen}
        onClose={() => setKeyModalOpen(false)}
        title="New access key"
        description={selectedBucket ? `For bucket ${selectedBucket.name}` : ""}
        footer={
          <>
            <Button variant="neutral" onClick={() => setKeyModalOpen(false)} disabled={createKey.isPending}>
              Cancel
            </Button>
            <Button loading={createKey.isPending}
              variant="primary"
              disabled={createKey.isPending || (!keyForm.canRead && !keyForm.canWrite)}
              onClick={() => createKey.mutate()}
            >
              {createKey.isPending ? "Creatingâ€¦" : "Create key"}
            </Button>
          </>
        }
      >
        <div className="space-y-3">
          <div>
            <Label htmlFor="s3-key-name">Name</Label>
            <Input
              id="s3-key-name"
              value={keyForm.name}
              onChange={(event) => setKeyForm({ ...keyForm, name: event.target.value })}
              placeholder="orchid-oaks uploads"
              autoFocus
            />
          </div>
          <div>
            <Label htmlFor="s3-key-app">Application (optional link)</Label>
            <Select
              id="s3-key-app"
              value={keyForm.applicationId}
              onChange={(event) => setKeyForm({ ...keyForm, applicationId: event.target.value })}
            >
              <option value="">No application</option>
              {envApps.map((app) => (
                <option key={app.id} value={app.id}>
                  {app.name}
                </option>
              ))}
            </Select>
          </div>
          <div className="flex gap-5">
            <label className="flex items-center gap-2 text-[12px] text-muted">
              <input
                type="checkbox"
                checked={keyForm.canRead}
                onChange={(event) => setKeyForm({ ...keyForm, canRead: event.target.checked })}
              />
              Read (download, list)
            </label>
            <label className="flex items-center gap-2 text-[12px] text-muted">
              <input
                type="checkbox"
                checked={keyForm.canWrite}
                onChange={(event) => setKeyForm({ ...keyForm, canWrite: event.target.checked })}
              />
              Write (upload, delete)
            </label>
          </div>
          <p className="text-[11px] text-faint">
            The secret is shown once after creation. Use â€œAttachâ€ afterwards to write the S3 env
            vars into the application automatically.
          </p>
        </div>
      </Modal>

      <Modal
        open={secretReveal !== null}
        onClose={() => setSecretReveal(null)}
        title="Access key secret"
        description="Save this now â€” anyone with these values can access the bucket with this key's permissions."
        footer={
          <Button variant="primary" onClick={() => setSecretReveal(null)}>
            Done
          </Button>
        }
      >
        {secretReveal && (
          <div className="space-y-3">
            <div>
              <Label>Access key ID</Label>
              <div className="flex items-center gap-2">
                <Input value={secretReveal.accessKeyId} readOnly className="font-mono" />
                <Button variant="ghost" size="icon" title="Copy access key ID" onClick={() => void copyText("Access key ID", secretReveal.accessKeyId)}>
                  <Copy className="h-3.5 w-3.5" />
                </Button>
              </div>
            </div>
            <div>
              <Label>Secret access key</Label>
              <div className="flex items-center gap-2">
                <Input value={secretReveal.secret} readOnly className="font-mono" type="text" />
                <Button variant="ghost" size="icon" title="Copy secret" onClick={() => void copyText("Secret", secretReveal.secret)}>
                  <Copy className="h-3.5 w-3.5" />
                </Button>
              </div>
            </div>
            <div>
              <Label>Environment snippet</Label>
              <Textarea
                value={envSnippet({
                  endpoint: storage.internalEndpoint ?? "",
                  publicEndpoint: storage.publicEndpoint || storage.internalEndpoint || "",
                  bucket: secretReveal.bucketName,
                  region: storage.region ?? "",
                  accessKeyId: secretReveal.accessKeyId,
                  secret: secretReveal.secret,
                  forcePathStyle: storage.forcePathStyle,
                })}
                readOnly
                rows={7}
                className="font-mono text-[11px]"
              />
            </div>
          </div>
        )}
      </Modal>

      <Modal
        open={attachTarget !== null}
        onClose={() => setAttachTarget(null)}
        title="Attach key to application"
        description="Writes S3_ENDPOINT_URL, S3_BUCKET, S3_REGION, AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY (and public endpoint) into the application's environment."
        footer={
          <>
            <Button variant="neutral" onClick={() => setAttachTarget(null)} disabled={attachKey.isPending}>
              Cancel
            </Button>
            <Button loading={attachKey.isPending}
              variant="primary"
              disabled={attachKey.isPending || attachAppId === ""}
              onClick={() => attachTarget && attachKey.mutate(attachTarget)}
            >
              {attachKey.isPending ? "Attachingâ€¦" : "Attach"}
            </Button>
          </>
        }
      >
        <div>
          <Label htmlFor="s3-attach-app">Application</Label>
          <Select
            id="s3-attach-app"
            value={attachAppId}
            onChange={(event) => setAttachAppId(event.target.value)}
          >
            <option value="">Select an application</option>
            {envApps.map((app) => (
              <option key={app.id} value={app.id}>
                {app.name}
              </option>
            ))}
          </Select>
          {envApps.length === 0 && (
            <p className="mt-1 text-[11px] text-faint">
              No applications in this environment yet â€” create one first, then attach.
            </p>
          )}
        </div>
      </Modal>

      <Modal
        open={revokeTarget !== null}
        onClose={() => setRevokeTarget(null)}
        title="Revoke access key"
        footer={
          <>
            <Button variant="neutral" onClick={() => setRevokeTarget(null)} disabled={revokeKey.isPending}>
              Cancel
            </Button>
            <Button loading={revokeKey.isPending} variant="danger" disabled={revokeKey.isPending} onClick={() => revokeTarget && revokeKey.mutate(revokeTarget)}>
              {revokeKey.isPending ? "Revokingâ€¦" : "Revoke key"}
            </Button>
          </>
        }
      >
        <p className="text-[12.5px] leading-relaxed text-muted">
          Revoke <span className="font-medium text-ink">{revokeTarget?.name}</span>? Applications
          using it lose bucket access immediately.
        </p>
      </Modal>

      <Modal
        open={deleteBucketTarget !== null}
        onClose={() => {
          setDeleteBucketTarget(null);
          setForceDelete(false);
        }}
        title="Delete bucket"
        footer={
          <>
            <Button
              variant="neutral"
              onClick={() => {
                setDeleteBucketTarget(null);
                setForceDelete(false);
              }}
              disabled={deleteBucket.isPending}
            >
              Cancel
            </Button>
            <Button loading={deleteBucket.isPending}
              variant="danger"
              disabled={deleteBucket.isPending}
              onClick={() => deleteBucket.mutate(forceDelete)}
            >
              {deleteBucket.isPending ? "Deletingâ€¦" : "Delete bucket"}
            </Button>
          </>
        }
      >
        <div className="space-y-3">
          <p className="text-[12.5px] leading-relaxed text-muted">
            Delete bucket <span className="font-mono text-ink">{deleteBucketTarget?.name}</span> and
            revoke its access keys?
          </p>
          <label className="flex items-center gap-2 text-[12px] text-muted">
            <input
              type="checkbox"
              checked={forceDelete}
              onChange={(event) => setForceDelete(event.target.checked)}
            />
            The bucket still contains objects â€” delete them too (only after checking backups)
          </label>
        </div>
      </Modal>
    </div>
  );
}

