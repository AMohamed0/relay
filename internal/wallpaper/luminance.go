package wallpaper

import "math"

// luminance is how light a colour looks, from 0 to 1, as WCAG measures it.
func luminance(rgb [3]int) float64 {
	var l [3]float64
	for i, c := range rgb {
		v := float64(c) / 255
		if v <= 0.04045 {
			l[i] = v / 12.92
		} else {
			l[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*l[0] + 0.7152*l[1] + 0.0722*l[2]
}
