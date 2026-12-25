import { createHash, createSign, randomBytes } from "node:crypto";
import { readFileSync } from "node:fs";
import { createServer, type Server } from "node:https";
import type { AddressInfo } from "node:net";
import { inflateRawSync } from "node:zlib";

const file = (name: string) => readFileSync(`${process.env.E2E_CERTIFICATES}/${name}`, "utf8");
export const certificate = { key: file("sso.key"), cert: file("sso.pem") };

type Person = { id: string; email: string; name: string };

const escape = (text: string) => text.replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;").replaceAll('"', "&quot;");
const stamp = (inSeconds: number) => new Date(Date.now() + inSeconds * 1000).toISOString().replace(/\.\d+Z$/, "Z");
const c14n = "http://www.w3.org/2001/10/xml-exc-c14n#";
const ds = "http://www.w3.org/2000/09/xmldsig#";

/**
 * A company's identity provider, as far as signing in needs one. Whoever `person` is has signed
 * in there already. It writes XML in its canonical form by hand, like ee/saml/samltest.
 */
export class IdentityProvider {
  person: Person = { id: "nobody", email: "nobody@acme.com", name: "Nobody" };
  /** The IDs of people whose accounts the company has turned off. */
  deactivated = new Set<string>();
  /** Whom the answers are for, if that is not who asks. */
  audience: string | undefined;
  #server: Server;

  constructor(readonly url: string) {
    this.#server = createServer(certificate, (request, response) => {
      const { searchParams } = new URL(request.url!, url);
      const asked = searchParams.get("SAMLRequest");
      if (!asked) return void response.writeHead(404).end();
      const xml = inflateRawSync(Buffer.from(asked, "base64")).toString();
      const acs = /AssertionConsumerServiceURL="([^"]+)"/.exec(xml)![1]!;
      const answer = this.deactivated.has(this.person.id)
        ? this.#respond("Responder", "")
        : this.#respond("Success", this.#assertion(/ ID="([^"]+)"/.exec(xml)![1]!, acs, /Issuer[^>]*>([^<]+)</.exec(xml)![1]!));
      response.writeHead(200, { "Content-Type": "text/html" }).end(`<!doctype html><link rel="icon" href="data:,"><form method="post" action="${acs}">
        <input type="hidden" name="SAMLResponse" value="${Buffer.from(answer).toString("base64")}">
        <input type="hidden" name="RelayState" value="${escape(searchParams.get("RelayState") ?? "")}">
        </form><script>document.forms[0].submit()</script>`);
    });
  }

  listen = () => new Promise<void>((done) => this.#server.listen(0, "127.0.0.1", done));
  close = () => void this.#server.close();
  get port() {
    return (this.#server.address() as AddressInfo).port;
  }

  metadata() {
    const der = certificate.cert.replace(/-----[^-]+-----|\s/g, "");
    return `<md:EntityDescriptor xmlns:md="urn:oasis:names:tc:SAML:2.0:metadata" entityID="${this.url}/metadata">
  <md:IDPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol">
    <md:KeyDescriptor use="signing"><ds:KeyInfo xmlns:ds="${ds}"><ds:X509Data><ds:X509Certificate>${der}</ds:X509Certificate></ds:X509Data></ds:KeyInfo></md:KeyDescriptor>
    <md:SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect" Location="${this.url}/sso"/>
  </md:IDPSSODescriptor>
</md:EntityDescriptor>`;
  }

  #respond(status: "Responder" | "Success", content: string) {
    return `<samlp:Response xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" ID="_${randomBytes(16).toString("hex")}" Version="2.0"><samlp:Status><samlp:StatusCode Value="urn:oasis:names:tc:SAML:2.0:status:${status}"></samlp:StatusCode></samlp:Status>${content}</samlp:Response>`;
  }

  #assertion(request: string, acs: string, issuer: string) {
    const id = `_${randomBytes(16).toString("hex")}`;
    const attribute = (name: string, value: string) =>
      `<saml:Attribute Name="${name}"><saml:AttributeValue>${escape(value)}</saml:AttributeValue></saml:Attribute>`;
    const before = `<saml:Assertion xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion" ID="${id}" IssueInstant="${stamp(0)}" Version="2.0"><saml:Issuer>${this.url}/metadata</saml:Issuer>`;
    const after =
      `<saml:Subject><saml:NameID Format="urn:oasis:names:tc:SAML:2.0:nameid-format:persistent">${escape(this.person.id)}</saml:NameID>` +
      `<saml:SubjectConfirmation Method="urn:oasis:names:tc:SAML:2.0:cm:bearer"><saml:SubjectConfirmationData InResponseTo="${request}" NotOnOrAfter="${stamp(300)}" Recipient="${acs}"></saml:SubjectConfirmationData></saml:SubjectConfirmation></saml:Subject>` +
      `<saml:Conditions NotBefore="${stamp(-60)}" NotOnOrAfter="${stamp(300)}"><saml:AudienceRestriction><saml:Audience>${this.audience ?? issuer}</saml:Audience></saml:AudienceRestriction></saml:Conditions>` +
      `<saml:AuthnStatement AuthnInstant="${stamp(0)}"><saml:AuthnContext><saml:AuthnContextClassRef>urn:oasis:names:tc:SAML:2.0:ac:classes:unspecified</saml:AuthnContextClassRef></saml:AuthnContext></saml:AuthnStatement>` +
      `<saml:AttributeStatement>${attribute("email", this.person.email)}${attribute("displayName", this.person.name)}</saml:AttributeStatement></saml:Assertion>`;
    const digest = createHash("sha256").update(before + after).digest("base64");
    const info = `<ds:SignedInfo xmlns:ds="${ds}"><ds:CanonicalizationMethod Algorithm="${c14n}"></ds:CanonicalizationMethod><ds:SignatureMethod Algorithm="http://www.w3.org/2001/04/xmldsig-more#rsa-sha256"></ds:SignatureMethod><ds:Reference URI="#${id}"><ds:Transforms><ds:Transform Algorithm="${ds}enveloped-signature"></ds:Transform><ds:Transform Algorithm="${c14n}"></ds:Transform></ds:Transforms><ds:DigestMethod Algorithm="http://www.w3.org/2001/04/xmlenc#sha256"></ds:DigestMethod><ds:DigestValue>${digest}</ds:DigestValue></ds:Reference></ds:SignedInfo>`;
    const signature = createSign("sha256").update(info).sign(certificate.key, "base64");
    return `${before}<ds:Signature xmlns:ds="${ds}">${info}<ds:SignatureValue>${signature}</ds:SignatureValue></ds:Signature>${after}`;
  }
}
