import { copyWithToast } from "@/shared/hooks/use-copy";

export const errorText = (error: unknown) =>
  error instanceof Error ? error.message : String(error);

export const ENGINE_LABELS: Record<string, string> = {
  seaweedfs: "SeaweedFS",
  garage: "Garage",
};

export interface SecretReveal {
  bucketName: string;
  accessKeyId: string;
  secret: string;
}

export async function copyText(label: string, value: string): Promise<void> {
  await copyWithToast(value, label);
}

export function slug(s: string): string {
  return s
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
}

export function envSnippet(parts: {
  endpoint: string;
  publicEndpoint: string;
  bucket: string;
  region: string;
  accessKeyId: string;
  secret: string;
  forcePathStyle?: boolean;
}): string {
  return [
    `S3_ENDPOINT_URL=${parts.endpoint}`,
    `S3_PUBLIC_ENDPOINT_URL=${parts.publicEndpoint}`,
    `S3_BUCKET=${parts.bucket}`,
    `S3_REGION=${parts.region}`,
    `AWS_ACCESS_KEY_ID=${parts.accessKeyId}`,
    `AWS_SECRET_ACCESS_KEY=${parts.secret}`,
    `S3_FORCE_PATH_STYLE=${parts.forcePathStyle ?? true}`,
  ].join("\n");
}
