package certview

import "strings"

// names is what Chromium calls object identifiers: x509_certificate_model.cc and
// x509_certificate_model_base.cc, in the English of Windows.
var names = table(`
2.5.4.3 CN
2.5.4.8 ST
2.5.4.10 O
2.5.4.11 OU
2.5.4.46 dnQualifier
2.5.4.6 C
2.5.4.5 serialNumber
2.5.4.7 L
0.9.2342.19200300.100.1.25 DC
0.9.2342.19200300.100.1.3 MAIL
0.9.2342.19200300.100.1.1 UID
1.2.840.113549.1.9.1 emailAddress
2.5.4.15 businessCategory
1.3.6.1.4.1.311.60.2.1.1 jurisdictionLocalityName
1.3.6.1.4.1.311.60.2.1.2 jurisdictionStateOrProvinceName
1.3.6.1.4.1.311.60.2.1.3 jurisdictionCountryName
2.5.4.9 STREET
2.5.4.17 postalCode
1.3.6.1.5.5.7.25.3 trustAnchorID
2.16.840.1.113730.1.1 Netscape Certificate Type
2.16.840.1.113730.1.2 Netscape Certificate Base URL
2.16.840.1.113730.1.3 Netscape Certificate Revocation URL
2.16.840.1.113730.1.4 Netscape Certification Authority Revocation URL
2.16.840.1.113730.1.7 Netscape Certificate Renewal URL
2.16.840.1.113730.1.8 Netscape Certification Authority Policy URL
2.16.840.1.113730.1.12 Netscape Certificate SSL Server Name
2.16.840.1.113730.1.13 Netscape Certificate Comment
2.16.840.1.113730.1.14 Netscape Lost Password URL
2.16.840.1.113730.1.15 Netscape Certificate Renewal Time
2.16.840.1.113730.4.1 Netscape International Step-Up
2.5.29.9 Certificate Subject Directory Attributes
2.5.29.14 Certificate Subject Key ID
2.5.29.35 Certification Authority Key ID
2.5.29.15 Certificate Key Usage
2.5.29.17 Certificate Subject Alternative Name
2.5.29.18 Certificate Issuer Alternative Name
2.5.29.19 Certificate Basic Constraints
2.5.29.30 Certificate Name Constraints
2.5.29.31 CRL Distribution Points
2.5.29.32 Certificate Policies
2.5.29.33 Certificate Policy Mappings
2.5.29.36 Certificate Policy Constraints
2.5.29.37 Extended Key Usage
1.3.6.1.5.5.7.1.1 Authority Information Access
1.3.6.1.4.1.11129.2.4.2 Signed Certificate Timestamp List
1.3.6.1.5.5.7.1.3 Qualified Certificate Statements
0.4.0.194112.1.4 ETSI QEVCP-w
0.4.0.194112.1.5 ETSI QNCP-w
0.4.0.1862.1.1 ETSI QcCompliance
0.4.0.1862.1.6 ETSI QcType
0.4.0.1862.1.6.3 ETSI qct-web
1.3.6.1.4.1.311.20.2 Microsoft Certificate Template Name
1.3.6.1.4.1.311.21.1 Microsoft CA Version
1.3.6.1.4.1.311.20.2.3 Microsoft Principal Name
1.3.6.1.4.1.311.25.1 Microsoft Domain GUID
1.3.6.1.4.1.311.21.10 Microsoft Application Policies
1.3.6.1.4.1.311.21.7 Microsoft Certificate Template
1.3.6.1.4.1.311.2.1.21 Microsoft Individual Code Signing
1.3.6.1.4.1.311.2.1.22 Microsoft Commercial Code Signing
1.3.6.1.4.1.311.10.3.1 Microsoft Trust List Signing
1.3.6.1.4.1.311.10.3.2 Microsoft Time Stamping
1.3.6.1.4.1.311.10.3.3 Microsoft Server Gated Cryptography
1.3.6.1.4.1.311.10.3.4 Microsoft Encrypting File System
1.3.6.1.4.1.311.10.3.4.1 Microsoft File Recovery
1.3.6.1.4.1.311.10.3.5 Microsoft Windows Hardware Driver Verification
1.3.6.1.4.1.311.10.3.10 Microsoft Qualified Subordination
1.3.6.1.4.1.311.10.3.11 Microsoft Key Recovery
1.3.6.1.4.1.311.10.3.12 Microsoft Document Signing
1.3.6.1.4.1.311.10.3.13 Microsoft Lifetime Signing
1.3.6.1.4.1.311.20.2.2 Microsoft Smart Card Logon
1.3.6.1.4.1.311.21.6 Microsoft Key Recovery Agent
1.2.840.113549.1.1.1 PKCS #1 RSA Encryption
1.2.840.113549.1.1.2 PKCS #1 MD2 With RSA Encryption
1.2.840.113549.1.1.3 PKCS #1 MD4 With RSA Encryption
1.2.840.113549.1.1.4 PKCS #1 MD5 With RSA Encryption
1.2.840.113549.1.1.5 PKCS #1 SHA-1 With RSA Encryption
1.2.840.113549.1.1.11 PKCS #1 SHA-256 With RSA Encryption
1.2.840.113549.1.1.12 PKCS #1 SHA-384 With RSA Encryption
1.2.840.113549.1.1.13 PKCS #1 SHA-512 With RSA Encryption
1.2.840.10045.4.1 X9.62 ECDSA Signature with SHA-1
1.2.840.10045.4.3.2 X9.62 ECDSA Signature with SHA-256
1.2.840.10045.4.3.3 X9.62 ECDSA Signature with SHA-384
1.2.840.10045.4.3.4 X9.62 ECDSA Signature with SHA-512
1.2.840.10045.2.1 Elliptic Curve Public Key
1.2.840.10045.3.1.7 SECG elliptic curve secp256r1 (aka ANSI X9.62 prime256v1, NIST P-256)
1.3.132.0.34 SECG elliptic curve secp384r1 (aka NIST P-384)
1.3.132.0.35 SECG elliptic curve secp521r1 (aka NIST P-521)
2.16.840.1.101.3.4.3.17 ML-DSA-44
2.16.840.1.101.3.4.3.18 ML-DSA-65
2.16.840.1.101.3.4.3.19 ML-DSA-87
1.3.6.1.5.5.7.6.67 Merkle Tree proof
1.3.6.1.5.5.7.6.36 Unsigned
2.5.29.37.0 Any
1.3.6.1.5.5.7.3.1 TLS WWW Server Authentication
1.3.6.1.5.5.7.3.2 TLS WWW Client Authentication
1.3.6.1.5.5.7.3.3 Code Signing
1.3.6.1.5.5.7.3.4 Email Protection
1.3.6.1.5.5.7.3.8 Time Stamping
1.3.6.1.5.5.7.3.9 Signing OCSP Responses
1.3.6.1.5.5.7.2.1 Certification Practice Statement Pointer
1.3.6.1.5.5.7.2.2 User Notice
`)

// texts are the strings of the page itself (certificate_viewer_ui.cc).
var texts = map[string]string{
	"general": "General", "details": "Details", "modifications": "Modifications", "close": "Close",
	"export": "Export...", "exportA11yLabel": "Export selected certificate",
	"issuedTo": "Issued To", "issuedBy": "Issued By", "cn": "Common Name (CN)", "o": "Organization (O)", "ou": "Organizational Unit (OU)",
	"validity": "Validity Period", "issuedOn": "Issued On", "expiresOn": "Expires On",
	"fingerprints": "SHA-256 Fingerprints", "sha256": "Certificate", "spki": "Public Key",
	"hierarchy": "Certificate Hierarchy", "certFields": "Certificate Fields", "certFieldVal": "Field Value", "certError": broken,
}

const (
	broken  = "Error: Unable to decode certificate"
	unknown = "Error: Unable to decode extension"
	absent  = "<Not Part Of Certificate>"
)

func table(lines string) map[string]string {
	m := map[string]string{}
	for l := range strings.Lines(strings.TrimSpace(lines)) {
		id, name, _ := strings.Cut(strings.TrimSpace(l), " ")
		m[id] = name
	}
	return m
}
