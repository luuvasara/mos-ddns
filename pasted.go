package main

// An update address as the services show it: inside a wget or curl command, with a
// word that stands for the address to set, ex. __MYIP__.

import (
	"errors"
	"regexp"
	"strings"
)

var (
	pastedURL = regexp.MustCompile(`https?://[^\s'"]+(?:"[^\s'"]+")?[^\s'"]*`)
	// options that change what is sent, which an address alone cannot carry; a value may follow without a space (-uname:password)
	moreThanAddress = regexp.MustCompile(`(?:^|\s)(?:-[a-zA-Z]*[udHXFT]|--(?:user|data|header|request|form|upload-file|json|method|post|body|http-user|http-password|password)[a-z-]*)`)
	// how OPNsense, Synology, pfSense, OpenWrt, FRITZ!Box and ClouDNS write "the address"
	placeholder = regexp.MustCompile(`(?i)__MYIP(?:V6)?__|%IP%|\[IP\]|<(?:custom-)?ip(?:v?[46])?(?:addr)?>|\{ip\}`)
	ipParameter = regexp.MustCompile(`(?i)([?&])([^=&?#\s]+)=(?:` + placeholder.String()[4:] + `)(&|$)`)
)

// pastedAddress takes the address out of what was pasted, and the name of the
// parameter whose value was a word for the address to set.
func pastedAddress(text string) (address, parameter string, err error) {
	// The words hold no quotes or spaces, so the address is found with them in it.
	found := pastedURL.FindAllString(text, -1)
	if len(found) > 1 {
		return "", "", errors.New("more than one address was pasted: add an entry for each")
	}
	if len(found) == 0 {
		return strings.TrimSpace(text), "", nil // checked by whoever asked
	}
	if moreThanAddress.MatchString(strings.Replace(text, found[0], "", 1)) {
		return "", "", errors.New("the command sends more than its address, ex. a user name or a header; only an address can be called")
	}
	address = strings.ReplaceAll(found[0], `"`, "")
	if strings.Contains(address, `\`) && strings.TrimSpace(text) != address {
		return "", "", errors.New("the address in the command has a backslash, which the command line takes out: paste the address alone, without it")
	}
	// Only the query has parameters; a word in the path or after # is refused below.
	if at := strings.IndexByte(address, '?'); at >= 0 {
		end := len(address)
		if hash := strings.IndexByte(address, '#'); hash > at {
			end = hash
		}
		query := address[at:end]
		if m := ipParameter.FindStringSubmatch(query); m != nil {
			parameter = m[2]
			query = strings.TrimRight(ipParameter.ReplaceAllString(query, "$1"), "?&")
			address = address[:at] + query + address[end:]
		}
	}
	if word := placeholder.FindString(address); word != "" {
		return "", "", errors.New("the address found cannot be put in place of " + word + ": it is only sent as the whole value of one parameter, ex. ?ip=" + word)
	}
	return address, parameter, nil
}

// takePasted does so for an entry of a service that is not in the list.
func takePasted(e Entry) error {
	address, parameter, err := pastedAddress(str(e, "url"))
	if err != nil {
		return err
	}
	if !strings.HasPrefix(address, "https://") {
		return errors.New("the update address must begin with https://, as it usually holds a password")
	}
	e["url"] = address
	for _, key := range []string{"ipv4key", "ipv6key"} {
		if parameter != "" && str(e, key) == "" {
			e[key] = parameter
		}
	}
	return nil
}
