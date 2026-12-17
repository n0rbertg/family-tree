// A throw-away TLS certificate for the browser tests: an ECDSA P-256 key and
// a self-signed X.509 certificate for the given host names, valid for a few
// days around now. Made at test time and kept in memory; nothing is read
// from or written to disk, and no openssl is needed in the test image.
//
// Node has no API that writes a certificate, so the few DER structures are
// put together here (RFC 5280, section 4.1). The browser is told to accept
// the certificate (Playwright's ignoreHTTPSErrors); Node-side test clients
// trust exactly this certificate (`ca`).
import { generateKeyPairSync, randomBytes, sign } from 'node:crypto';

function length(n) {
  if (n < 0x80) return Buffer.from([n]);
  const bytes = [];
  for (let rest = n; rest > 0; rest >>= 8) bytes.unshift(rest & 0xff);
  return Buffer.from([0x80 | bytes.length, ...bytes]);
}

/** One DER element: tag, length, content. */
function der(tag, ...content) {
  const body = Buffer.concat(content);
  return Buffer.concat([Buffer.from([tag]), length(body.length), body]);
}

const sequence = (...content) => der(0x30, ...content);
const set = (...content) => der(0x31, ...content);
const oid = (hex) => der(0x06, Buffer.from(hex, 'hex'));
const utf8 = (text) => der(0x0c, Buffer.from(text, 'utf8'));
const octets = (content) => der(0x04, content);
const bits = (content) => der(0x03, Buffer.from([0]), content);

function integer(bytes) {
  // Positive: a leading zero byte when the top bit is set.
  const body = bytes[0] & 0x80 ? Buffer.concat([Buffer.from([0]), bytes]) : bytes;
  return der(0x02, body);
}

function utcTime(date) {
  const text = date.toISOString().replace(/[-:T]/g, '').slice(2, 14) + 'Z';
  return der(0x17, Buffer.from(text, 'ascii'));
}

const OID = {
  ecdsaWithSha256: '2a8648ce3d040302', // 1.2.840.10045.4.3.2
  commonName: '550403', // 2.5.4.3
  subjectAltName: '551d11', // 2.5.29.17
  basicConstraints: '551d13', // 2.5.29.19
  keyUsage: '551d0f', // 2.5.29.15
  extKeyUsage: '551d25', // 2.5.29.37
  serverAuth: '2b06010505070301', // 1.3.6.1.5.5.7.3.1
};

/**
 * @param {string[]} hosts DNS names the certificate is for; the first is the common name.
 * @returns {{ key: string, cert: string }} PEM texts.
 */
export function throwAwayCertificate(hosts) {
  if (hosts.length === 0) throw new Error('throwAwayCertificate: no host names');
  const { privateKey, publicKey } = generateKeyPairSync('ec', { namedCurve: 'prime256v1' });
  const algorithm = sequence(oid(OID.ecdsaWithSha256));
  const name = sequence(set(sequence(oid(OID.commonName), utf8(hosts[0]))));
  const day = 24 * 60 * 60 * 1000;
  const serial = randomBytes(16);
  serial[0] &= 0x7f;
  serial[0] |= 0x40;

  const extension = (id, critical, value) =>
    sequence(oid(id), ...(critical ? [der(0x01, Buffer.from([0xff]))] : []), octets(value));
  const extensions = sequence(
    // Not a certificate authority.
    extension(OID.basicConstraints, true, sequence()),
    // digitalSignature (bit 0): 7 unused bits, 1000 0000.
    extension(OID.keyUsage, true, der(0x03, Buffer.from([0x07, 0x80]))),
    extension(OID.extKeyUsage, false, sequence(oid(OID.serverAuth))),
    // dNSName is [2] IMPLICIT IA5String.
    extension(
      OID.subjectAltName,
      false,
      sequence(...hosts.map((host) => der(0x82, Buffer.from(host, 'ascii')))),
    ),
  );

  const tbs = sequence(
    der(0xa0, integer(Buffer.from([2]))), // version 3
    integer(serial),
    algorithm,
    name, // issuer
    sequence(utcTime(new Date(Date.now() - day)), utcTime(new Date(Date.now() + 7 * day))),
    name, // subject: self-signed
    publicKey.export({ type: 'spki', format: 'der' }),
    der(0xa3, extensions),
  );
  const signature = sign('sha256', tbs, privateKey); // DER ECDSA-Sig-Value
  const certificate = sequence(tbs, algorithm, bits(signature));

  const pem = certificate
    .toString('base64')
    .replace(/(.{64})/g, '$1\n')
    .trimEnd();
  return {
    key: privateKey.export({ type: 'pkcs8', format: 'pem' }).toString(),
    cert: `-----BEGIN CERTIFICATE-----\n${pem}\n-----END CERTIFICATE-----\n`,
  };
}
