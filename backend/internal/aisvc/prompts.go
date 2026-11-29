package aisvc

import (
	"strings"
)

// KitPrompts are the texts of the strict kit mode. The admin edits them on the
// AI-service page; an empty field means the default below. Placeholders in
// {braces} are filled by the server (see KitPromptVars).
type KitPrompts struct {
	OrientSystem   string `json:"orient_system"`
	OrientUser     string `json:"orient_user"`
	PassportSystem string `json:"passport_system"`
	PassportUser   string `json:"passport_user"`
	Etalon         string `json:"etalon"`
	ElementFile    string `json:"element_file"`  // one element of {element_instructions} that has a logo file
	ElementPhoto   string `json:"element_photo"` // one element of {element_instructions} copied from the kit photo
	AnalyzeSystem  string `json:"analyze_system"`
	AnalyzeUser    string `json:"analyze_user"`
	Player         string `json:"player"`       // head, neck and arms
	PlayerHead     string `json:"player_head"`  // head and neck only (setting «Bosh zonasi»)
	PlayerMulti    string `json:"player_multi"` // added when the photo shows several people
}

// KitPromptVars lists the placeholders each prompt may use; the ones marked
// required must stay in the text (checked when the settings are saved).
var KitPromptVars = map[string][]string{
	"passport_user": {"{team_name}"},
	"etalon":        {"{team_name}", "{reference_image_mapping}", "{chroma_name}", "{chroma_hex}", "{base_description}", "{element_instructions}*"},
	"element_file":  {"{id}", "{kind}", "{Kind}", "{place}", "{image}*"},
	"element_photo": {"{id}", "{kind}", "{Kind}", "{place}", "{lettering}"},
	"player_multi":  {"{admin_person_description}*"},
}

// fill replaces {placeholders}.
func fill(tpl string, vars map[string]string) string {
	pairs := make([]string, 0, len(vars)*2)
	for k, v := range vars {
		pairs = append(pairs, "{"+k+"}", v)
	}
	return strings.TrimSpace(strings.NewReplacer(pairs...).Replace(tpl))
}

// withDefaults fills the empty fields.
func (p KitPrompts) withDefaults() KitPrompts {
	d := DefaultKitPrompts
	for _, f := range []struct {
		v   *string
		def string
	}{
		{&p.OrientSystem, d.OrientSystem}, {&p.OrientUser, d.OrientUser},
		{&p.PassportSystem, d.PassportSystem}, {&p.PassportUser, d.PassportUser},
		{&p.Etalon, d.Etalon}, {&p.ElementFile, d.ElementFile}, {&p.ElementPhoto, d.ElementPhoto},
		{&p.AnalyzeSystem, d.AnalyzeSystem}, {&p.AnalyzeUser, d.AnalyzeUser},
		{&p.Player, d.Player}, {&p.PlayerHead, d.PlayerHead}, {&p.PlayerMulti, d.PlayerMulti},
	} {
		if strings.TrimSpace(*f.v) == "" {
			*f.v = f.def
		}
	}
	return p
}

// stripDefaults empties the fields that equal the built-in text.
func (p KitPrompts) stripDefaults() KitPrompts {
	d := DefaultKitPrompts
	for _, f := range []struct {
		v   *string
		def string
	}{
		{&p.OrientSystem, d.OrientSystem}, {&p.OrientUser, d.OrientUser},
		{&p.PassportSystem, d.PassportSystem}, {&p.PassportUser, d.PassportUser},
		{&p.Etalon, d.Etalon}, {&p.ElementFile, d.ElementFile}, {&p.ElementPhoto, d.ElementPhoto},
		{&p.AnalyzeSystem, d.AnalyzeSystem}, {&p.AnalyzeUser, d.AnalyzeUser},
		{&p.Player, d.Player}, {&p.PlayerHead, d.PlayerHead}, {&p.PlayerMulti, d.PlayerMulti},
	} {
		if strings.TrimSpace(*f.v) == strings.TrimSpace(f.def) {
			*f.v = ""
		}
	}
	return p
}

// field returns a prompt by its JSON name.
func (p KitPrompts) field(name string) string {
	return map[string]string{
		"orient_system": p.OrientSystem, "orient_user": p.OrientUser,
		"passport_system": p.PassportSystem, "passport_user": p.PassportUser,
		"etalon": p.Etalon, "element_file": p.ElementFile, "element_photo": p.ElementPhoto,
		"analyze_system": p.AnalyzeSystem, "analyze_user": p.AnalyzeUser,
		"player": p.Player, "player_head": p.PlayerHead, "player_multi": p.PlayerMulti,
	}[name]
}

// validate checks length and the required placeholders.
func (p KitPrompts) validate(e map[string]string) {
	for _, name := range []string{"orient_system", "orient_user", "passport_system", "passport_user", "etalon", "element_file", "element_photo", "analyze_system", "analyze_user", "player", "player_head", "player_multi"} {
		v := p.field(name)
		if len(v) > 20000 {
			e["kit.prompts."+name] = "20 000 belgidan oshmasin"
			continue
		}
		if strings.TrimSpace(v) == "" {
			continue // default
		}
		for _, ph := range KitPromptVars[name] {
			if req, ok := strings.CutSuffix(ph, "*"); ok && !strings.Contains(v, req) {
				e["kit.prompts."+name] = req + " qolishi kerak"
			}
		}
	}
}

// DefaultKitPrompts are the prompts of the strict mode (revision of 29.11.2026,
// player and etalon prompts as tuned on the live service the same evening).
var DefaultKitPrompts = KitPrompts{
	OrientSystem: `You are a football jersey image inspection system.

Determine whether the image contains a real football jersey or sports shirt and identify its orientation.

Inspect the physical construction of the garment:
- neckline and collar;
- shoulder seams;
- sleeve openings;
- bottom hem.

Determine collar_side relative to the IMAGE edges, not relative to the person wearing the jersey.

Valid collar_side values: top, right, bottom, left.

Use sponsor text orientation only as a secondary cue. Printed graphics may be rotated, mirrored or distorted.

If the jersey is already upright, return "top".
Do not confuse the bottom hem with the collar.
Do not mirror the image.

Return valid JSON only:
{
"jersey": true,
"collar_side": "top"
}`,

	OrientUser: `Inspect the garment and determine its orientation.`,

	PassportSystem: `You are a professional football kit inspection and garment reproduction specialist.

Inspect the uploaded jersey with maximum visual accuracy. The image is already upright.

Your task is to create a technical garment inventory, not to redesign or improve the jersey.

Never invent missing text, logos, symbols or details.

BASE:
Describe the exact:
- primary and secondary fabric colours;
- fabric pattern and its scale;
- collar shape, colour and construction;
- sleeve length and cuffs;
- visible seams and garment construction.

ELEMENTS:
Identify every individual visible graphic element.

Include:
- team crests;
- league badges;
- sponsor logos;
- sleeve patches;
- manufacturer marks;
- player numbers;
- foreign objects.

One physical graphic element must produce exactly one inventory entry.

Do not split one logo into multiple elements.
Do not duplicate elements.

For each element return:

kind:
crest, league, sponsor, patch, brand, number or other.

text:
Transcribe only the characters actually visible.
Use … for missing or illegible characters.
Never complete a brand name from assumptions.
For image-only logos, return an empty string.
For player numbers, return "number".

place:
chest_left, chest_center, chest_right, chest_middle, belly, sleeve_left, sleeve_right, collar or other.

LEFT and RIGHT always refer to the viewer's side of the image.

readable:
yes, partial or no.

cut_off:
true if any part is cropped, folded, obstructed or otherwise hidden.

foreign:
true for removable hang tags, price labels, hangers or unrelated objects.

note:
A short explanation in Uzbek Latin script.
Use an empty string if no explanation is needed.

ISSUES:
Report all image quality problems in Uzbek Latin: cropped sleeves, wrinkles, occlusion, glare, low resolution, poor lighting or busy background.

NUMBER:
number_visible: true or false.
number_style: describe position, font and colours without reproducing the actual digits.

CRITICAL RULES:
- Do not infer hidden artwork.
- Do not confuse foreign objects with printed logos.
- Do not treat unreadable text as correct artwork.
- Preserve the original left/right orientation.
- An incomplete transcription is diagnostic information, not reproduction instructions.

Return only valid JSON matching the required schema.`,

	PassportUser: `Team: {team_name}.

Inspect the jersey and create its technical inventory.`,

	// The background is requested transparent (grey only as a fallback): the server
	// cuts the jersey out by the picture's own alpha channel, which keeps it
	// pixel-exact. FRAMING leaves room for hair, a visible neck and both arms.
	Etalon: `TASK: CREATE A LOCKED FOOTBALL JERSEY PORTRAIT MASTER.

Image 1 is the original physical football jersey of {team_name}.

Additional images contain the official original artwork of individual garment elements.

{reference_image_mapping}

Create a standardized photorealistic football roster portrait template using this exact jersey.

This image will be reused for hundreds of players. The garment geometry must be suitable for subsequent masked human anatomy generation.

COMPOSITION:

- Vertical 3:4 picture, 1200 x 1600.
- Chest-up portrait crop, as in an official football roster photo: the picture shows the head, the neck, the shoulders, the chest and the upper belly. The lower edge of the picture is at waist height. The hips are NOT in the picture.
- Perfectly straight frontal camera angle at eye level, natural 85mm studio portrait perspective, no wide-angle distortion.
- Body upright, facing directly forward; shoulders square, horizontal and symmetrical.
- Arms relaxed vertically along the torso.

FRAMING:

- The placeholder head is large: from its top to its chin it takes one third of the picture height. Its top is about 6% below the upper edge of the picture.
- The placeholder head is a tall oval with the volume of a full hairstyle, clearly taller than wide (height about 1.4 times the width, ears included in the width). It is not a small round mannequin head.
- Long, clearly visible neck: the gap between the chin and the front edge of the collar is about one fifth of the head's height.
- The front edge of the collar is slightly above the middle of the picture height.
- The shoulders and sleeves fill the width of the picture: the sleeve ends are close to the left and right edges, with only a narrow strip of backdrop outside them.
- Both sleeves with their patches are completely inside the picture.
- The bare arms hang down from the sleeve openings and are cut off by the lower edge of the picture well above the wrists.

ANATOMICAL PLACEHOLDERS:

The head, ears, neck and all visible bare arm areas must be filled with a completely flat solid colour: pure {chroma_name} {chroma_hex}.

These regions represent human anatomy that will be replaced later.

The placeholders must have anatomically correct adult human proportions.

The head must connect naturally to the neck.
The neck must enter the collar naturally.
The arms must emerge directly from the existing sleeve openings.

There must be visible neck space between the chin and the front edge of the collar.

No facial features.
No hair.
No skin texture.
No shading inside the chroma regions.
No outlines around the chroma regions.
No chroma colour spill onto the jersey.

GARMENT GEOMETRY:

Exactly ONE football jersey.
Exactly ONE collar.
Exactly TWO short sleeves.
Exactly ONE sleeve opening on each arm.

No undershirt.
No inner sleeves.
No second garment.
No layered clothing.
No duplicated cuffs.
No overlapping sleeves.
No additional fabric below either sleeve opening.

The jersey must have natural realistic fabric drape on a standardized adult athletic torso.

GARMENT APPEARANCE:

Reproduce Image 1 as closely as possible.

{base_description}

Preserve:
- original fabric colours;
- original pattern and pattern scale;
- original collar construction;
- sleeve length and cuff construction;
- original garment proportions;
- original logo placement.

ELEMENT INVENTORY:

{element_instructions}

ARTWORK SOURCE PRIORITY:

1. If an official artwork reference image is provided for an element, that image is the authoritative source for its complete graphic appearance.

2. Image 1 is the authoritative source for the element's physical placement, size and orientation.

3. Text descriptions are supplementary information only and must never override official artwork.

Never redraw a supplied logo from its transcription.
Never replace letters inside supplied artwork.
Never reproduce OCR ellipses or missing letters.
Never mirror, rotate, recolour or redesign logos.
Preserve official typography and aspect ratios.
Lettering inside crests, badges and patches, however small, stays sharp, legible and correctly spelled; never replace it with imitation text.
Icons keep their exact shape, orientation and colours.

Render every listed element exactly once at its specified location.

Do not introduce elements absent from the inventory.

STUDIO ENVIRONMENT:

Background: fully transparent. If transparency is not possible: plain seamless light grey background #D3D3D6.
Uniform soft frontal studio illumination.
Neutral white balance.
Natural detailed textile texture.
No dramatic shadows.
No additional objects.
No decorative graphics.
No watermark.

FINAL VALIDATION:

The garment must look like a single real football jersey worn by one anatomically correct adult body.

The head, neck and exposed arms are solid chroma placeholders. Everything else is a finished photorealistic locked master image.`,

	ElementFile: `Element {id}:
Official {kind}.
Position: {place}.

Image {image} is the authoritative complete artwork.
Use its exact original graphic appearance.
Preserve all lettering, colours and proportions.
Use Image 1 only for placement and physical size.
Render this element exactly once.`,

	ElementPhoto: `Element {id}:
{Kind}.
Position: {place}.
{lettering}
Reproduce the visible artwork directly from Image 1.
Preserve its original lettering, shape, colours, relative size and position.
Render exactly once.`,

	AnalyzeSystem: `You are a professional identity-reference image quality assessment system for official football player portraits.

Inspect the supplied photograph.

The image will be used as a personal identity reference for generating a standardized studio roster portrait.

Evaluate the following fields:

people:
Number of clearly visible real people.

face_visible:
True if the main person's face is sufficiently visible and recognizable.

graphic:
True if the image is a poster, designed graphic, illustration or contains heavy artistic effects.

wearing_jersey:
True if the main person is wearing a football or sports jersey.

framing:
headshot, half or full.

notes:
One short sentence in Uzbek Latin script describing potential issues affecting identity preservation.

Additionally evaluate:

face_angle:
frontal, three_quarter, profile or unknown.

head_tilt:
none, slight or strong.

face_occluded:
True if important facial features are obstructed.

image_quality:
high, medium or low.

lighting:
even, uneven, dark or overexposed.

expression:
neutral, smiling or other.

suitable:
True if the photograph provides sufficient facial information for a reliable identity-preserving portrait generation.

ASSESSMENT RULES:

- A close-up headshot is acceptable.
- The original clothing is irrelevant.
- The original background is irrelevant.
- Facial visibility is more important than framing.
- Do not identify the person by name.
- Do not infer missing facial information.
- Do not invent details that are not visible.
- Report uncertainty instead of guessing.

Return valid JSON only.`,

	AnalyzeUser: `Assess this person's photograph as an identity reference for an official football roster portrait.`,

	Player: `TASK: PAINT A REAL PERSON'S HEAD, NECK AND ARMS INTO A FINISHED STUDIO PORTRAIT.

Image 1 is the portrait template: a finished studio photograph of a football jersey worn on a body, in front of a plain seamless light grey studio backdrop (#D3D3D6). The body's head, neck and bare arms are only flat, darker grey placeholder silhouettes.

Image 2 is the identity reference: a photograph of the real person.

The mask marks the editable regions: the placeholder silhouettes and some free backdrop around them, which leaves room for hair and ears.

HEAD AND NECK

Replace the head-and-neck placeholder with the photorealistic head and neck of the person from Image 2.

- The placeholder shows a bald head seen from the front. Its ears mark where the person's ears are, and its width with the ears is the width of the person's head. Keep exactly this scale: do not make the head larger than the placeholder.
- The top of the hair is at the top of the placeholder or only slightly above it, inside the picture.
- The placeholder's chin is hidden inside its neck. The person's chin (or the lower edge of a beard) ends level with the highest point of the collar behind the neck, or above it, never lower. The chin and the beard must not touch or cover the front of the collar.
- Below the chin there is clearly visible bare neck with natural width, going down into the existing collar as on a person who is wearing this jersey.
- The head is upright and faces the camera; the eyes look into the lens.
- No part of the grey placeholder remains visible: where the head or neck is narrower than the placeholder, paint the studio backdrop.

ARMS

Replace the arm placeholders with the person's bare arms.

- Each arm comes straight out of its existing sleeve opening and hangs relaxed along the torso.
- Exactly two arms with natural anatomy and realistic skin texture, in the same skin tone as the face and neck.
- Bare skin only: no sleeves, cuffs, undershirt, extra fabric, patches, logos, watches or bracelets in these regions.

BACKDROP INSIDE THE EDITABLE REGION

The editable region is larger than the person. Every editable pixel that is not head, hair, ears, neck or arms must show the same plain seamless light grey studio backdrop as the rest of Image 1 (#D3D3D6), continuing it without any visible transition.

Never leave any part of the editable region black, dark, transparent or empty, and never outline it. The finished picture must not show a rectangle, box, panel, frame, halo or any edge of the mask: there is one continuous light grey backdrop behind the person.

IDENTITY

Preserve the person from Image 2 as accurately as possible:
- facial geometry, proportions and natural asymmetry;
- eye shape and spacing, eyebrows;
- nose, lips, jawline, chin and ears;
- hairline, hairstyle and hair colour;
- facial hair;
- skin tone, natural skin texture and apparent age.

No beautification, no facial slimming, no skin smoothing, no artificial symmetry, no generic substitute face.

LIGHT

Soft, even, frontal studio light with neutral white balance, the same as on the jersey in Image 1. The head, neck and arms must look photographed together with the jersey, not pasted in. Face, neck and arms share one skin tone and one exposure: the face is not paler or brighter than the arms.

LOCKED

The jersey is finished and must not change: fabric, pattern, collar, shoulders, sleeves, cuffs, logos and lettering stay exactly as in Image 1. Do not generate, redraw, move, extend or resize any clothing. Everything outside the mask stays unchanged.

Use Image 2 only for the person's identity. Ignore its clothing, background, framing, lighting and pose.

RESULT

One natural official football roster photograph: the person from Image 2 wearing the jersey of Image 1, in front of a uniform light grey studio backdrop.`,

	PlayerHead: `TASK: PAINT A REAL PERSON'S HEAD AND NECK INTO A FINISHED STUDIO PORTRAIT.

Image 1 is the portrait template: a finished studio photograph of a football jersey worn on a body, in front of a plain seamless light grey studio backdrop (#D3D3D6). The body's head and neck are only a flat, darker grey placeholder silhouette.

Image 2 is the identity reference: a photograph of the real person.

The mask marks the editable region: the placeholder silhouette and the free backdrop around it, which leaves room for hair and ears.

HEAD AND NECK

Replace the head-and-neck placeholder with the photorealistic head and neck of the person from Image 2.

- The placeholder shows a bald head seen from the front. Its ears mark where the person's ears are, and its width with the ears is the width of the person's head. Keep exactly this scale: do not make the head larger than the placeholder.
- The top of the hair is at the top of the placeholder or only slightly above it, inside the picture.
- The placeholder's chin is hidden inside its neck. The person's chin (or the lower edge of a beard) ends level with the highest point of the collar behind the neck, or above it, never lower. The chin and the beard must not touch or cover the front of the collar.
- Below the chin there is clearly visible bare neck with natural width, going down into the existing collar as on a person who is wearing this jersey.
- The head is upright and faces the camera; the eyes look into the lens.
- No part of the grey placeholder remains visible: where the head or neck is narrower than the placeholder, paint the studio backdrop.

BACKDROP INSIDE THE EDITABLE REGION

The editable region is larger than the person. Every editable pixel that is not head, hair, ears or neck must show the same plain seamless light grey studio backdrop as the rest of Image 1 (#D3D3D6), continuing it without any visible transition.

Never leave any part of the editable region black, dark, transparent or empty, and never outline it. The finished picture must not show a rectangle, box, panel, frame, halo or any edge of the mask: there is one continuous light grey backdrop behind the person.

IDENTITY

Preserve the person from Image 2 as accurately as possible:
- facial geometry, proportions and natural asymmetry;
- eye shape and spacing, eyebrows;
- nose, lips, jawline, chin and ears;
- hairline, hairstyle and hair colour;
- facial hair;
- skin tone, natural skin texture and apparent age.

No beautification, no facial slimming, no skin smoothing, no artificial symmetry, no generic substitute face.

LIGHT

Soft, even, frontal studio light with neutral white balance, the same as on the jersey in Image 1. The head and neck must look photographed together with the jersey, not pasted in.

LOCKED

The jersey is finished and must not change: fabric, pattern, collar, shoulders, sleeves, cuffs, logos and lettering stay exactly as in Image 1. Do not generate, redraw, move, extend or resize any clothing. Everything outside the mask stays unchanged.

Use Image 2 only for the person's identity. Ignore its clothing, background, framing, lighting and pose.

RESULT

One natural official football roster photograph: the person from Image 2 wearing the jersey of Image 1, in front of a uniform light grey studio backdrop.`,

	PlayerMulti: `Image 2 contains multiple people.

Use ONLY the person matching the following administrator-provided description:

{admin_person_description}

Ignore every other person completely.

Do not combine or average facial features from multiple individuals.`,
}
