package live

func ValidImageSrc(src string) bool { return len(src) <= maxImageSrc && imageSrcRe.MatchString(src) }
