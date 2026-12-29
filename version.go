// Hand-written (not generated).

package finatic

// Version is the SDK release. The release workflow refuses a tag that does not
// match it.
const Version = "0.10.0"

// SDKName identifies this SDK in the X-Finatic-SDK header.
const SDKName = "finatic-server-go"

// SDKHeaderName is sent on every request as "<SDKName>/<Version>" so Finatic
// can see which SDK versions are in use. It carries no user data.
const SDKHeaderName = "X-Finatic-SDK"

// SDKHeaderValue is the X-Finatic-SDK header value.
const SDKHeaderValue = SDKName + "/" + Version
