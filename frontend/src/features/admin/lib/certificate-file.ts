/**
 * A certificate file as PEM text. Windows exports a .cer in DER, the binary
 * form, unless told otherwise; the server takes PEM alone.
 */
export async function certificateFileToPEM(file: Blob): Promise<string> {
  const bytes = new Uint8Array(await file.arrayBuffer());
  // DER starts with an ASN.1 SEQUENCE of a two-byte length.
  if (bytes[0] !== 0x30 || bytes[1] !== 0x82) {
    return new TextDecoder().decode(bytes);
  }
  let binary = "";
  for (const b of bytes) binary += String.fromCharCode(b);
  const lines = btoa(binary).match(/.{1,64}/g) ?? [];
  return `-----BEGIN CERTIFICATE-----\n${lines.join("\n")}\n-----END CERTIFICATE-----\n`;
}
