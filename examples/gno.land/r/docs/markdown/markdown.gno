package markdown

import "strings"

// this package can be used to test markdown rendering engines.

func Render(path string) string {
	output := `# Markdown on Gno

## Introduction

Markdown on Gno is based on standard markdown, but also has some unique features, making it the Gno Flavored Markdown. This document describes the current markdown support in Gno, demonstrating both the syntax and its rendered output.

> [!NOTE]
> Markdown support in Gno is still evolving. New features and improvements will be added in future releases.

## Basic Syntax

### Headings

Headings are created using hash symbols (#). The number of hash symbols indicates the heading level.

±±±markdown
# Heading 1
## Heading 2
### Heading 3
#### Heading 4
##### Heading 5
###### Heading 6
±±±

# Heading 1
## Heading 2
### Heading 3
#### Heading 4
##### Heading 5
###### Heading 6

### Text Formatting

You can format text using the following syntax:

±±±markdown
**Bold text**
*Italic text*
~~Strikethrough text~~
**Bold and _nested italic_**
***All bold and italic***
±±±

**Bold text**
*Italic text*
~~Strikethrough text~~
**Bold and _nested italic_**
***All bold and italic***

### Links

Links can be created using the following syntax:

±±±markdown
[Link text](https://example.com)
[Link with title](https://example.com "Link title")
±±±

[Link text](https://example.com)
[Link with title](https://example.com "Link title")

### Lists

Unordered lists use asterisks, plus signs, or hyphens:

±±±markdown
* Item 1
* Item 2
  * Nested item 1
  * Nested item 2
±±±

* Item 1
* Item 2
  * Nested item 1
  * Nested item 2

Ordered lists use numbers:

±±±markdown
1. First item
2. Second item
   1. Nested item 1
   2. Nested item 2
±±±

1. First item
2. Second item
   1. Nested item 1
   2. Nested item 2

### Blockquotes

Blockquotes are created using the > character:

±±±markdown
> This is a blockquote
>
>> It can span multiple lines
±±±

> This is a blockquote
>
>> It can span multiple lines

### Code

Inline code uses single backticks:

±±±markdown
Use ±func main()± to define the entry point.
±±±

Use ±func main()± to define the entry point.

Code blocks use triple backticks with an optional language identifier:

<!-- XXX: make the example with 'gno' instead of 'go' -->

±±±markdown
±±±go
package main

func main() {
    println("Hello, Gno!")
}
±±±

±±±go
package main

func main() {
    println("Hello, Gno!")
}
±±±

### Horizontal Rules

Horizontal rules are created using three or more asterisks, hyphens, or underscores:

±±±markdown
---
±±±

---

### Task Lists

Gno supports task lists for tracking to-do items:

±±±markdown
- [x] Completed task
- [ ] Pending task
- [ ] Another pending task
- [x] Another completed task
±±±

- [x] Completed task
- [ ] Pending task
- [ ] Another pending task
- [x] Another completed task

### Footnotes

Gno supports footnotes for adding references and citations:

±±±markdown
Here is a sentence with a footnote[^1].

[^1]: This is the footnote content.
±±±

Here is a sentence with a footnote[^1].

[^1]: This is the footnote content.

You can also use multiple footnotes in the same document:

±±±markdown
This is the first sentence with a footnote[^1].
This is another sentence with a different footnote[^2].

[^1]: First footnote content.
[^2]: Second footnote content with more details.
±±±

This is the first sentence with a footnote[^1].
This is another sentence with a different footnote[^2].

[^1]: First footnote content.
[^2]: Second footnote content with more details.

## Tables

Tables are created using pipes and hyphens:

±±±markdown
| Header 1 | Header 2 |
| -------- | -------- |
| Cell 1   | Cell 2   |
| Cell 3   | Cell 4   |
±±±

| Header 1 | Header 2 |
| -------- | -------- |
| Cell 1   | Cell 2   |
| Cell 3   | Cell 4   |

## Images

Images can be included using the following syntax:

±±±markdown
![Alt text](/public/imgs/gnoland.svg "Optional title")
±±±

![Alt text](/public/imgs/gnoland.svg "Optional title")

> [!CAUTION]
> Non-SVG ±data:± image URIs are erased at render time: the image validator empties ±<img src>±, producing ±src=""± with no error signal. ±data:image/svg+xml± is the one ±data:± form that survives. Remote ±https://± URLs pass the renderer untouched; whether the browser loads them is then governed by the CSP allowlist below.

The browser-side CSP allowlist (what passes after the renderer step) includes:

±±±markdown
// Gno-related hosts
"https://gnolang.github.io"
"https://sa.gno.services"

// Other providers should respect DMCA guidelines
// NOTE: Feel free to open a PR to add more providers here :)

// imgur
"https://imgur.com"
"https://*.imgur.com"

// GitHub
"https://*.github.io"
"https://github.com"
"https://*.githubusercontent.com"

// IPFS: the gateway gnoweb is configured with (-ipfs-gateway),
// https://ipfs.filebase.io by default
±±±

Content on IPFS is written with an ±ipfs://± (or ±ipns://±) URL, which gnoweb
resolves through its IPFS gateway. URLs on retired public gateways, such as
±https://ipfs.io/ipfs/...±, are rewritten to that gateway too:

±±±markdown
![Alt text](ipfs://bafybeigdyrzt5sfp7udm7hu76uh7y26nf3efuylqabf3oclgtqy55fbzdi)
±±±


## Gno-Specific Features

### HTML Support

By design, most typical HTML support is disabled in Gno's markdown implementation. This is an intentional decision for both security and ecosystem cohesion.

While traditional markdown often allows arbitrary HTML tags, Gno Flavored Markdown takes a more controlled approach:

- We may progressively whitelist certain HTML components or add custom ones over time
- Our priority is to enhance our flavored markdown to natively support all essential components
- We aim to eventually support all the initially HTML-supported features, but with syntax that is:
  - More readable when viewing the source directly
  - More integrable with custom browsers such as gnobro in CLI

This approach allows for a more consistent rendering experience across different Gno interfaces while maintaining security and readability as core principles.

### Columns

Gno-Flavored Markdown introduces a column layout system that uses special tags. You can create columns with
±<gno-columns>± blocks and separate the content with ±<gno-columns-sep />±.

#### Basic Syntax
±±±markdown
<gno-columns>
Left content

<gno-columns-sep />

Right content
</gno-columns>
±±±

- Renders as:

---

<gno-columns>
Left content

<gno-columns-sep />

Right content
</gno-columns>

---

#### Key Features

1. **Multiple Columns**:

Depending on the screen size. A maximum of four rows can be displayed in
one row.

***Note**: Any overflow will result in items being displayed in the next row. Also, keep in mind that on smaller screens
(e.g., phones), this overflow may occur with fewer elements.*

±±±markdown
<gno-columns>
First column

<gno-columns-sep />

Second column

<gno-columns-sep />

Third column

<gno-columns-sep />

Fourth column

<gno-columns-sep />

Fifth column
</gno-columns>
±±±

- Renders as:

---

<gno-columns>
First column

<gno-columns-sep />

Second column

<gno-columns-sep />

Third column

<gno-columns-sep />

Fourth column

<gno-columns-sep />

Fifth column
</gno-columns>

---

2. **Mixed Content**:

Columns can be mixed with any markdown content

***Note**: Nested columns are currently not possible*

±±±markdown
<gno-columns>
### Text Section
Paragraph with _formatting_

<gno-columns-sep />

My Image ![Alt](/public/imgs/gnoland.svg)
</gno-columns>
±±±

- Renders as:

---

<gno-columns>
### Text Section
Paragraph with _formatting_

<gno-columns-sep />

My Image ![Alt](/public/imgs/gnoland.svg)
</gno-columns>

---

### Frames

Wrap any markdown in ±<gno-frame>± and ±</gno-frame>± (each on its own line) to draw a thin rounded border
around it, e.g. around a hero or a call to action.

±±±markdown
<gno-frame>
## Build on gno.land

Write your first realm in minutes. [Get started](/r/docs/home)
</gno-frame>
±±±

- Renders as:

---

<gno-frame>
## Build on gno.land

Write your first realm in minutes. [Get started](/r/docs/home)
</gno-frame>

---

A frame alone in a column renders as a card; cards in the same row share a height.

±±±markdown
<gno-columns>
<gno-frame>
**[Adena](https://adena.app)**

Browser wallet for gno.land.
</gno-frame>
<gno-columns-sep>
<gno-frame>
**[Gnoscan](https://gnoscan.io)**

Block explorer for gno.land, with transactions, realms and accounts.
</gno-frame>
</gno-columns>
±±±

- Renders as:

---

<gno-columns>
<gno-frame>
**[Adena](https://adena.app)**

Browser wallet for gno.land.
</gno-frame>
<gno-columns-sep>
<gno-frame>
**[Gnoscan](https://gnoscan.io)**

Block explorer for gno.land, with transactions, realms and accounts.
</gno-frame>
</gno-columns>

---

A frame can also hold a whole grid, cards included:

±±±markdown
<gno-frame>
## Apps
<gno-columns>
<gno-frame>
**[Adena](https://adena.app)**
</gno-frame>
<gno-columns-sep>
<gno-frame>
**[Gnoscan](https://gnoscan.io)**
</gno-frame>
</gno-columns>
</gno-frame>
±±±

- Renders as:

---

<gno-frame>
## Apps
<gno-columns>
<gno-frame>
**[Adena](https://adena.app)**
</gno-frame>
<gno-columns-sep>
<gno-frame>
**[Gnoscan](https://gnoscan.io)**
</gno-frame>
</gno-columns>
</gno-frame>

---

***Note**: Frames take no attributes and open only at the top level of the page or of a column: not inside a list, a quote, an alert or directly inside another frame. A grid inside a frame must close before the frame does; otherwise the frame ends just before the grid.*

### Forms

Gno-Flavored Markdown introduces a secure form system that integrates directly with realms. The system uses custom HTML-like tags that are rendered with proper styling and validation.

#### Basic Usage

Create a form using the ±<gno-form>± tag and add inputs with ±<gno-input>±:

±±±markdown
<gno-form>
  <gno-input name="name" placeholder="Enter your name" />
  <gno-input name="email" placeholder="Enter your email" />
</gno-form>
±±±

<gno-form>
  <gno-input name="name" placeholder="Enter your name" />
  <gno-input name="email" placeholder="Enter your email" />
</gno-form>

#### Form Structure

1. **Form Container**
   - Must start with ±<gno-form>± and end with ±</gno-form>±
   - Optional attributes:
     - ±path±: Render path after form submission (e.g. ±path="user"± will redirect to ±:user?[params]±)
     - ±exec±: Specify a realm function to execute (e.g. ±exec="CreatePost"±).
       When set, fields must be defined manually and their ±name± attributes must match the function's parameter names in the same order they appear in the function signature.
   - Form data is always sent as query parameters
   - Cannot be nested (forms inside forms are not allowed)
   - Automatically includes a header showing the realm name

2. **Input Fields**
   - Created with ±<gno-input>± tag
   - Attributes:
     - ±name±: Unique identifier for the input (required)
     - ±type±: Type of input (optional, defaults to "text")
     - ±placeholder±: Hint text shown in the input (optional, defaults to "Enter value")
     - ±value±: Default value for non-selectable inputs (optional)
     - ±description±: Description of the input as title (optional - can be used as title for group of one or multiple inputs)
     - ±required±: Set to "true" to mark the field as required (optional)
     - ±readonly±: Set to "true" to make the field read-only (optional)
   - Supported input types:
     - ±type="text"± (default): For text input
     - ±type="number"±: For numeric values only (with browser validation)
     - ±type="email"±: For email addresses (with basic browser validation)
     - ±type="tel"±: For phone numbers (no specific validation)
     - ±type="password"±: For password input (masked characters)
     - ±type="radio"±: For single selection from a group (requires ±value± attribute)
     - ±type="checkbox"±: For multiple selections (requires ±value± attribute)
   - Additional attributes for radio/checkbox:
     - ±value±: The value to submit when selected (required for radio/checkbox)
     - ±checked±: Set to "true" to pre-select the option (optional)
   - Note: Input validation is handled by the browser's HTML5 validation
   - An unrecognized type is rejected: the field is dropped and replaced by an HTML error
     comment, and in ±exec± forms its argument is omitted from the generated command.
     Only an omitted or empty type falls back to "text"
   - Each input must have a unique name
   - Inputs are rendered with labels and proper styling

3. **Textarea Fields**
   - Created with ±<gno-textarea>± tag
   - Required attributes:
     - ±name±: Unique identifier for the textarea (required)
     - ±placeholder±: Hint text shown in the textarea (optional, defaults to "Enter value")
   - Optional attributes:
     - ±value±: Default content for the textarea (optional)
     - ±rows±: Number of visible rows (2-10, defaults to 4)
     - ±required±: Set to "true" to mark the field as required (optional)
     - ±readonly±: Set to "true" to make the field read-only (optional)
   - Perfect for longer text input like messages, descriptions, or comments
   - Each textarea must have a unique name
   - Textareas are rendered with labels and proper styling

4. **Select Fields**
   - Created with ±<gno-select>± tag (similar to radio buttons)
   - Required attributes:
     - ±name±: Unique identifier for the select group (required). Use underscores to separate words.
     - ±value±: The value to submit and display text (required)
   - Optional attributes:
     - ±description±: Description of the select group (optional)
     - ±selected±: Set to "true" to pre-select the option (optional)
     - ±required±: Set to "true" to mark the field as required (optional)
   - Multiple ±<gno-select>± elements with the same ±name± form a select group
   - All options with the same ±name± form a group where only one can be selected
   - The ±value± attribute serves both as the submitted value and the displayed text

#### Example Use Cases

1. Form with Path and Query Parameters
±±±markdown
<gno-form path="user">
  <gno-input name="username" type="text" placeholder="Enter username" />
  <gno-input name="age" type="number" placeholder="Your age" />
</gno-form>
±±±

<gno-form path="user">
  <gno-input name="username" type="text" placeholder="Enter username" />
  <gno-input name="age" type="number" placeholder="Your age" />
</gno-form>

This form will submit to ±:user?username=value&age=value± on the same realm.

2. Form with Query Parameters Only
±±±markdown
<gno-form>
  <gno-input name="recipient" type="text" placeholder="Enter recipient address" description="Recipient Information" />
  <gno-input name="email" type="email" placeholder="Your email" />
  <gno-input name="pswd" type="password" placeholder="Your password" />
</gno-form>
±±±

<gno-form>
  <gno-input name="recipient" type="text" placeholder="Enter recipient address" description="Recipient Information" />
  <gno-input name="email" type="email" placeholder="Your email" />
  <gno-input name="pswd" type="password" placeholder="Your password" />
</gno-form>

This form will submit to ±?recipient=value&email=value&pswd=value± on the same realm.

3. Form with Radio Buttons
±±±markdown
<gno-form>
  <gno-input name="color" type="radio" value="blue" description="What is your favorite color?" />
  <gno-input name="color" type="radio" value="red" />
  <gno-input name="color" type="radio" value="green" />
</gno-form>
±±±

<gno-form>
  <gno-input name="color" type="radio" value="blue" description="What is your favorite color?" />
  <gno-input name="color" type="radio" value="red" />
  <gno-input name="color" type="radio" value="green" />
</gno-form>

Radio buttons allow users to select one option from a group. All radio buttons with the same ±name± form a group where only one can be selected.

4. Form with Checkboxes
±±±markdown
<gno-form>
  <gno-input name="interests" type="checkbox" value="coding" description="What do you like to do?"/>
  <gno-input name="interests" type="checkbox" value="gaming" />
  <gno-input name="interests" type="checkbox" value="reading" />
  <gno-input name="newsletter" type="checkbox" value="subscribe" description="Subscribe to newsletter" placeholder="To get the latest news" checked="true" />
</gno-form>
±±±

<gno-form>
  <gno-input name="interests" type="checkbox" value="coding" description="What do you like to do?" />
  <gno-input name="interests" type="checkbox" value="gaming" />
  <gno-input name="interests" type="checkbox" value="reading" />
  <gno-input name="newsletter" type="checkbox" value="subscribe" description="Subscribe to newsletter" placeholder="To get the latest news" checked="true" />
</gno-form>

Checkboxes allow users to select multiple options. Use ±checked="true"± to pre-select a checkbox.

5. Form with Textarea
±±±markdown
<gno-form>
  <gno-input name="message" type="text" placeholder="Subject" />
  <gno-textarea name="content" placeholder="Enter your message here" rows="6" />
</gno-form>
±±±

<gno-form>
  <gno-input name="message" type="text" placeholder="Subject" />
  <gno-textarea name="content" placeholder="Enter your message here" rows="6" />
</gno-form>

Textareas are perfect for longer text input. The ±rows± attribute controls the height (2-10 rows, default is 4).

6. Form with Select Options
±±±markdown
<gno-form>
  <gno-select name="country" value="United States" description="Select your country" />
  <gno-select name="country" value="France" />
  <gno-select name="country" value="Germany" />
</gno-form>
±±±

<gno-form>
  <gno-select name="country" value="United States" description="Select your country" selected="true" />
  <gno-select name="country" value="France" />
  <gno-select name="country" value="Germany" />
</gno-form>

Select options work like radio buttons but with a more semantic meaning. All ±<gno-select>± elements with the same ±name± form a group where only one can be selected. Use ±selected="true"± to pre-select an option. The ±value± attribute serves both as the submitted value and the displayed text.

7. Complex Form with Mixed Elements
±±±markdown
<gno-form path="contact">
  <gno-input name="name" type="text" placeholder="Your full name" description="Your Information" />
  <gno-input name="email" type="email" placeholder="Your email address" />
  <gno-input name="age" type="number" placeholder="Your age" />
  
  <gno-input name="color" type="radio" value="blue" description="What is your favorite color?" />
  <gno-input name="color" type="radio" value="red" />
  <gno-input name="color" type="radio" value="green" />
  
  <gno-input name="interests" type="checkbox" value="tech" description="What do you like to do?" />
  <gno-input name="interests" type="checkbox" value="sports" />
  <gno-input name="interests" type="checkbox" value="music"/>
  
  <gno-select name="country" value="United States" description="Select your country" />
  <gno-select name="country" value="France" />
  <gno-select name="country" value="Germany" />

  <gno-textarea name="message" placeholder="Tell us about yourself" rows="5" />
</gno-form>
±±±

<gno-form path="contact">
  <gno-input name="name" type="text" placeholder="Your full name" description="Your Information" />
  <gno-input name="email" type="email" placeholder="Your email address" />
  <gno-input name="age" type="number" placeholder="Your age" />

  <gno-input name="color" type="radio" value="blue" description="What is your favorite color?" />
  <gno-input name="color" type="radio" value="red" />
  <gno-input name="color" type="radio" value="green" />

  <gno-input name="interests" type="checkbox" value="tech" description="What do you like to do?" />
  <gno-input name="interests" type="checkbox" value="sports" />
  <gno-input name="interests" type="checkbox" value="music"/>

  <gno-select name="country" value="United States" description="Select your country" />
  <gno-select name="country" value="France" />
  <gno-select name="country" value="Germany" />
  
  <gno-textarea name="message" placeholder="Tell us about yourself" rows="5" />
</gno-form>

This example shows how to combine all form element types in a single form.

8. Form with Default Values
±±±markdown
<gno-form>
  <gno-input name="username" type="text" placeholder="Enter username" value="Alice" />
  <gno-input name="age" type="number" placeholder="Your age" value="42" />
  <gno-textarea name="bio" placeholder="Short bio" rows="4" value="Super builder" />
</gno-form>
±±±

<gno-form>
  <gno-input name="username" type="text" placeholder="Enter username" value="Alice" />
  <gno-input name="age" type="number" placeholder="Your age" value="42" />
  <gno-textarea name="bio" placeholder="Short bio" rows="4" value="Super builder" />
</gno-form>

9. Form with Readonly Fields
The ±readonly="true"± attribute makes fields non-editable while displaying their values. This is useful for showing fixed values that users should see but cannot modify.

±±±markdown
<gno-form>
  <gno-input name="username" value="alice" readonly="true" description="Your fixed username" />
  <gno-input name="role" type="text" value="admin" readonly="true" />
  <gno-input name="status" type="radio" value="active" checked="true" readonly="true" description="Account status" />
  <gno-input name="status" type="radio" value="inactive" readonly="true" />
  <gno-input name="verified" type="checkbox" value="yes" checked="true" readonly="true" />
  <gno-textarea name="terms" value="Terms and conditions text..." rows="3" readonly="true" />
  <gno-select name="plan" value="premium" selected="true" readonly="true" description="Your subscription" />
  <gno-select name="plan" value="basic" readonly="true" />
</gno-form>
±±±

<gno-form>
  <gno-input name="username" value="alice" readonly="true" description="Your fixed username" />
  <gno-input name="role" type="text" value="admin" readonly="true" />
  <gno-input name="status" type="radio" value="active" checked="true" readonly="true" description="Account status" />
  <gno-input name="status" type="radio" value="inactive" readonly="true" />
  <gno-input name="verified" type="checkbox" value="yes" checked="true" readonly="true" />
  <gno-textarea name="terms" value="Terms and conditions text..." rows="3" readonly="true" />
  <gno-select name="plan" value="premium" selected="true" readonly="true" description="Your subscription" />
  <gno-select name="plan" value="basic" readonly="true" />
</gno-form>

**Note**: For text-based inputs and textareas, the HTML ±readonly± attribute is used. For radio buttons, checkboxes, and select dropdowns, ±disabled± is used instead since ±readonly± doesn't work on these elements in HTML.

10. Form with Required Fields
The ±required="true"± attribute marks fields as mandatory. Required fields display a "(required)" badge next to their label and use HTML5 browser validation.

±±±markdown
<gno-form>
  <gno-input name="username" placeholder="Enter username" required="true" />
  <gno-input name="email" type="email" placeholder="Your email" required="true" />
  <gno-textarea name="bio" placeholder="Tell us about yourself" rows="4" required="true" />
  <gno-select name="country" value="USA" required="true" />
  <gno-select name="country" value="France" />
  <gno-select name="country" value="Germany" />
</gno-form>
±±±

<gno-form>
  <gno-input name="username" placeholder="Enter username" required="true"/>
  <gno-input name="email" type="email" placeholder="Your email" required="true" />
  <gno-textarea name="bio" placeholder="Tell us about yourself" rows="4" required="true" />
  <gno-select name="country" value="USA" required="true" />
  <gno-select name="country" value="France" />
  <gno-select name="country" value="Germany" />
</gno-form>

Required fields are validated by the browser before submission. The form cannot be submitted until all required fields are filled.

11. Exec Form with Manual Fields
When using the ±exec± attribute, a command preview appears for the specified function. You must manually define form fields whose ±name± attributes match the function's parameter names, placed in the same order as they appear in the function signature.

±±±markdown
<gno-form exec="CreatePost">
  <gno-input name="title" type="text" placeholder="Post title" />
  <gno-textarea name="content" rows="5" placeholder="Post content"></gno-textarea>
  <gno-input name="tags" type="text" placeholder="Comma-separated tags" />
</gno-form>
±±±

<gno-form exec="CreatePost">
  <gno-input name="title" type="text" placeholder="Post title" />
  <gno-textarea name="content" rows="5" placeholder="Post content"></gno-textarea>
  <gno-input name="tags" type="text" placeholder="Comma-separated tags" />
</gno-form>

The command preview shows the full gnokey command with placeholders for each field value.

12. Exec Form with All Field Types
Here's an example demonstrating all supported field types in a single exec form:

±±±markdown
<gno-form exec="CreateProfile">
  <gno-input name="username" placeholder="Your username" description="Profile Information" />
  <gno-input name="age" type="number" placeholder="Your age" />
  <gno-textarea name="bio" placeholder="Tell us about yourself" rows="4" />
  <gno-select name="country" value="USA" description="Select your country" />
  <gno-select name="country" value="France" />
  <gno-select name="country" value="Germany" />
  <gno-input name="visibility" type="radio" value="public" description="Profile visibility" required="true" />
  <gno-input name="visibility" type="radio" value="private" />
  <gno-input name="notifications" type="checkbox" value="email" description="Notifications" checked="true" />
  <gno-input name="notifications" type="checkbox" value="sms" />
</gno-form>
±±±

<gno-form exec="CreateProfile">
  <gno-input name="username" placeholder="Your username" description="Profile Information" value="alice" />
  <gno-input name="age" type="number" placeholder="Your age" />
  <gno-textarea name="bio" placeholder="Tell us about yourself" rows="4" />
  <gno-select name="country" value="USA" description="Select your country" />
  <gno-select name="country" value="France" />
  <gno-select name="country" value="Germany" />
  <gno-input name="visibility" type="radio" value="public" description="Profile visibility" required="true" />
  <gno-input name="visibility" type="radio" value="private" />
  <gno-input name="notifications" type="checkbox" value="email" description="Notifications" checked="true" />
  <gno-input name="notifications" type="checkbox" value="sms" />
</gno-form>

All field types update the command preview in real-time as you interact with them.

#### Important Rules

1. **Validation Rules**:
   - Every ±<gno-input>± must have a ±name± attribute
   - Every ±<gno-textarea>± must have a ±name± attribute
   - Every ±<gno-select>± must have a ±name± attribute. Each ±<gno-select>± is one option
     in the group, so it also needs a ±value±, but that is not validated: without one it
     renders as an extra blank option rather than an error
   - Duplicate attribute names are not allowed (except for radio, checkbox, and select groups)
   - Forms must be properly closed
   - Nested forms will not render
   - Radio and checkbox inputs must have a ±value± attribute
   - The ±checked± attribute is only valid for radio and checkbox inputs
   - The ±selected± attribute is only valid for ±<gno-select>± elements
   - The ±readonly="true"± attribute makes fields non-editable (works on all field types)
   - The ±required="true"± attribute marks fields as required (works on input, textarea, and select)
   - Textarea ±rows± is clamped to the 2 to 10 range, and defaults to 4 when omitted or unparseable

2. **Security Features**:
   - Forms are processed on the realm where they are defined
   - Each form submission is associated with its realm
   - The realm name is displayed in the form header
   - Input validation is handled by the realm's smart contract

--- 

### Alerts

Alerts are a way to highlight important information in your markdown.

There are six types of alerts:

- INFO
- NOTE
- TIP
- SUCCESS
- WARNING
- CAUTION

**NOTE**: Alert types are case-insensitive: ±[!note]± and ±[!NOTE]± both match. An unrecognized type such as ±[!FOO]± falls back to INFO.

The alert boxes are expandable/collapsible and can have a title. 
By default, the alert boxes are opened. The title is optional and if not provided, the alert type will be used as the title.

±±±markdown
> [!NOTE]
> This is a note
±±±

> [!NOTE]
> This is a note

±±±markdown
> [!NOTE]-
> This is a closed note
±±±

> [!NOTE]-
> This is a closed note

±±±markdown
> [!NOTE] This is a note with title
> This is a note with title
±±±

> [!NOTE] This is a note with title
> This is a note with title

±±±markdown
> [!INFO]
> This is an info
±±±

> [!INFO]
> This is an info

±±±markdown
> [!TIP]
> This is a tip
±±±

> [!TIP]
> This is a tip

±±±
> [!SUCCESS]
> This is a success
±±±

> [!SUCCESS]
> This is a success

±±±
> [!WARNING]
> This is a warning
±±±

> [!WARNING]
> This is a warning

±±±
> [!CAUTION]
> This is a caution
±±±

> [!CAUTION]
> This is a caution

±±±markdown
> [!FOO]
> The default alert if a wrong alert type is used
±±±

> [!FOO]
> This is the default alert

±±±markdown
> [!NOTE]
> This is a note
> > [!NOTE]
> > This is a scoped note
±±±

> [!NOTE]
> This is a note
> > [!NOTE]
> > This is a scoped note

### Buttons

A button is a link styled as a call to action. Write it as a single self-closing ±<gno-button />± tag, on one line, with everything in attributes:

- ±href± (required): the destination, resolved like a markdown link (internal, external, ±$help± transaction links). ±javascript:±, ±data:± and other unsafe URLs are rejected.
- ±label± (required): the button text, shown as plain text (markdown inside it is not interpreted).
- ±variant± (optional): ±outline±, and the alert kinds ±note±, ±tip±, ±caution±, ±warning±, ±success±, ±info±, space-separated. Unknown values are ignored.

±±±markdown
<gno-button href="/r/gnoland/blog" label="Read the blog" />
±±±

<gno-button href="/r/gnoland/blog" label="Read the blog" />

±±±markdown
<gno-button href="/r/docs/home" label="Default" />
<gno-button href="/r/docs/home" label="Outline" variant="outline" />
<gno-button href="/r/docs/home" label="Caution" variant="caution" />
<gno-button href="/r/docs/home" label="Warning" variant="warning" />
<gno-button href="/r/docs/home" label="Info" variant="info" />
<gno-button href="/r/docs/home" label="Note" variant="note" />
<gno-button href="/r/docs/home" label="Tip" variant="tip" />
<gno-button href="/r/docs/home" label="Success" variant="success" />
<gno-button href="/r/docs/home" label="Caution outline" variant="caution outline" />
±±±

<gno-button href="/r/docs/home" label="Default" />
<gno-button href="/r/docs/home" label="Outline" variant="outline" />
<gno-button href="/r/docs/home" label="Caution" variant="caution" />
<gno-button href="/r/docs/home" label="Warning" variant="warning" />
<gno-button href="/r/docs/home" label="Info" variant="info" />
<gno-button href="/r/docs/home" label="Note" variant="note" />
<gno-button href="/r/docs/home" label="Tip" variant="tip" />
<gno-button href="/r/docs/home" label="Success" variant="success" />
<gno-button href="/r/docs/home" label="Caution outline" variant="caution outline" />

Buttons are inline, so they also work inside text, lists, tables, alerts and columns:

±±±markdown
Ready? <gno-button href="https://gno.land" label="Visit gno.land" variant="outline" />
±±±

Ready? <gno-button href="https://gno.land" label="Visit gno.land" variant="outline" />

Inside a table cell, write a ±|± in an attribute as ±&#124;± (for example ±label="A &#124; B"±): tables split cells on ±|± before the button is read.

A tag that is not self-closing (±<gno-button ...>±), that misses ±href± or ±label±, or that is split over several lines is not a button: it is treated as raw HTML and removed. Buttons are not rendered inside ±<gno-foreign>± content.

### Collapsible blocks

For neutral collapsible content (logs, JSON dumps, long changelogs) that should not carry alert styling, wrap the markdown in ±<gno-details>± and ±</gno-details>±, each on its own line. It renders as a bare expandable section.

The ±summary± attribute sets the plain-text label, ±Details± when it is left out. The block starts closed; add ±open± to start it open.

±±±markdown
<gno-details summary="Summary text">
arbitrary **markdown**
</gno-details>
±±±

<gno-details summary="Summary text">
arbitrary **markdown**
</gno-details>

±±±markdown
<gno-details summary="Open by default" open>
You can see me without clicking.
</gno-details>
±±±

<gno-details summary="Open by default" open>
You can see me without clicking.
</gno-details>

Blocks nest, and a close tag inside a code block stays part of the code:

±±±markdown
<gno-details summary="Outer">
<gno-details summary="Inner">
Nested content.
</gno-details>
</gno-details>
±±±

<gno-details summary="Outer">
<gno-details summary="Inner">
Nested content.
</gno-details>
</gno-details>

### Auto-linked Mentions and Addresses

Gno markdown automatically recognizes ±@username± mentions and Bech32 addresses, rendering both as links to a user profile.

> [!NOTE]
> Email addresses are **not** auto-linked: ±user@example.com± renders as plain text.

#### User Mentions

A ±@username± mention (letters, digits and underscores, 3 to 90 characters) is auto-linked to ±/u/{username}±.

±±±markdown
Ask @alice about it.
±±±

Ask @alice about it.

#### Bech32 Addresses

A Gno bech32 address (±g1± prefix, 39 to 92 characters) is auto-linked to the user profile at ±/u/{addr}± when its checksum is valid. A string that only looks like an address stays plain text.

±±±markdown
This is a GNO address: g1jg8mtutu9khhfwc4nxmuhcpftf0pajdhfvsqf5

This one has a wrong checksum: g1abc123def456ghi789jkl012mno345pqr678stu901vwx234yz5.
±±±

This is a GNO address: g1jg8mtutu9khhfwc4nxmuhcpftf0pajdhfvsqf5

This one has a wrong checksum: g1abc123def456ghi789jkl012mno345pqr678stu901vwx234yz5.

#### Custom Link Text

A bare ±@username± already links to ±/u/{username}±. Use an explicit link only when the text must differ from the name:

±±±markdown
[Alice's profile](/u/alice)
±±±

[Alice's profile](/u/alice)

### Icons

Put a small icon anywhere text goes (a heading, a paragraph, a list item, a table cell, a link label) with a
self-closing ±<gno-icon />± tag. It takes the size and color of the text around it.

±±±markdown
## <gno-icon name="rocket" /> Launch

- <gno-icon name="check-circle" label="Done" /> Audit
- <gno-icon name="clock" label="Pending" /> Mainnet

[<gno-icon name="book" /> Read the docs](/docs)
±±±

- Renders as:

---

## <gno-icon name="rocket" /> Launch

- <gno-icon name="check-circle" label="Done" /> Audit
- <gno-icon name="clock" label="Pending" /> Mainnet

[<gno-icon name="book" /> Read the docs](/docs)

---

Add ±label="…"± when the icon means something on its own (a status, a warning): screen readers announce it.
Leave it out for a decorative icon. A link or a heading that holds only an icon needs the label: it is
their only name, e.g. ±[<gno-icon name="globe" label="Website" />](https://example.com)±. No other attribute
is read.

Write the tag on one line, self-closing (±/>±), with a lowercase name exactly as listed. A tag that is not
self-closing, or whose name is unknown, renders nothing; the page source holds an HTML comment saying why.
A page renders at most 1,000 icons.

Some of the available names: ±star±, ±heart±, ±check-circle±, ±warning-triangle±, ±info±, ±wallet±, ±coin±,
±key±, ±lock±, ±shield±, ±user±, ±users±, ±calendar±, ±clock±, ±mail±, ±globe±, ±rocket±, ±lightning±,
±database±, ±server±, ±terminal±, ±branch±. All 491, with a picture of each, are in
[ICONS.md](https://github.com/gnolang/gno/blob/master/gno.land/pkg/gnoweb/markdown/ICONS.md).

### Mathematics

Supports mathematical expressions using LaTeX syntax, which are rendered as MathML for proper mathematical display. An expression that cannot be converted is shown as its source, like inline code.

#### Inline Math

Mathematical expressions can be written inline using single dollar signs:

±±±markdown
Einstein's famous equation is $E = mc^2$.
±±±

Einstein's famous equation is $E = mc^2$.

Greek letters and symbols:

±±±markdown
Greek letters: $\alpha, \beta, \gamma, \Delta, \Omega$

Mathematical operators: $+ - \times \div \pm \mp = \neq < > \leq \geq$

Functions: $\sin, \cos, \tan, \log, \ln, \exp, \max, \min$
±±±

Greek letters: $\alpha, \beta, \gamma, \Delta, \Omega$

Mathematical operators: $+ - \times \div \pm \mp = \neq < > \leq \geq$

Functions: $\sin, \cos, \tan, \log, \ln, \exp, \max, \min$

Inline math can also be written between ±\\(± and ±\\)±:

±±±markdown
The area of a circle is \\(\pi r^2\\).
±±±

The area of a circle is \\(\pi r^2\\).

#### Block Math

For larger mathematical expressions, use double dollar signs:

±±±markdown
$$
\int_{-\infty}^{\infty} e^{-x^2} dx = \sqrt{\pi}
$$
±±±

$$
\int_{-\infty}^{\infty} e^{-x^2} dx = \sqrt{\pi}
$$

Display math can also be written between ±\\[± and ±\\]±, or in a code fence whose language is ±math±, as on GitHub:

±±±±markdown
\\[
e^{i\pi} + 1 = 0
\\]

±±±math
\sum_{k=1}^{n} k = \frac{n(n+1)}{2}
±±±
±±±±

\\[
e^{i\pi} + 1 = 0
\\]

±±±math
\sum_{k=1}^{n} k = \frac{n(n+1)}{2}
±±±

A ±math± fence that cannot be converted stays a code block.

#### Dollar Signs

A single ±$± opens inline math only when the next character is not a space, and closes it only when the previous character is not a space and the next one is not a digit. Prices therefore stay text:

±±±markdown
It costs $5, or $ 10 with shipping, and $5 and $10 together.
±±±

It costs $5, or $ 10 with shipping, and $5 and $10 together.

The rule cannot tell every price from math: in ±$GNOT/$ATOM± the second ±$± follows a non-space, so the text between the two is read as math. Write ±\$± for a dollar sign that must stay text:

±±±markdown
The pair \$GNOT/\$ATOM, and a literal dollar in math: $\$5$.
±±±

The pair \$GNOT/\$ATOM, and a literal dollar in math: $\$5$.

#### Lines That Start a Block

Display math ends at a line that would start another Markdown block, such as a list item (±- ±, ±+ ±, ±1. ±), a quote (±> ±) or a heading (±#±), so that an unclosed ±$$± cannot swallow the rest of the page. A formula line that begins with a minus sign followed by a space is such a line; put an empty group ±{}± in front of it:

±±±markdown
$$
a
{}- b
$$
±±±

$$
a
{}- b
$$

#### Colours

±\color± and ±\textcolor± accept the theme colours ±red±, ±orange±, ±green±, ±blue±, ±purple± and ±gray± (or ±grey±), which stay readable in light and dark mode. Other colour names and hex or RGB values are ignored, and the expression keeps the text colour. ±\color± colours everything after it in its group, so put it in braces to colour one term; ±\textcolor± takes the term as its argument:

±±±markdown
${\color{red} a^2} + {\color{blue} b^2} = \textcolor{green}{c^2}$
±±±

${\color{red} a^2} + {\color{blue} b^2} = \textcolor{green}{c^2}$

#### Advanced Examples

Matrices:

±±±markdown
$$
\begin{pmatrix}
a & b \\
c & d
\end{pmatrix}
\begin{pmatrix}
x \\
y
\end{pmatrix} =
\begin{pmatrix}
ax + by \\
cx + dy
\end{pmatrix}
$$
±±±

$$
\begin{pmatrix}
a & b \\
c & d
\end{pmatrix}
\begin{pmatrix}
x \\
y
\end{pmatrix} =
\begin{pmatrix}
ax + by \\
cx + dy
\end{pmatrix}
$$

Complex equations with Greek letters:

±±±markdown
$$
\nabla \times \vec{E} = -\frac{\partial \vec{B}}{\partial t}
$$
±±±

$$
\nabla \times \vec{E} = -\frac{\partial \vec{B}}{\partial t}
$$

Fractions and roots:

±±±markdown
Fractions: $\frac{a}{b}$, $\frac{x^2 + y^2}{z^3}$

Square roots: $\sqrt{x}$, $\sqrt[3]{x}$, $\sqrt[n]{x}$

Superscripts and subscripts: $x^2$, $x_1$, $x^{2+3}$, $x_{i+1}$
±±±

Fractions: $\frac{a}{b}$, $\frac{x^2 + y^2}{z^3}$

Square roots: $\sqrt{x}$, $\sqrt[3]{x}$, $\sqrt[n]{x}$

Superscripts and subscripts: $x^2$, $x_1$, $x^{2+3}$, $x_{i+1}$

#### More complex examples:

Characteristic polynomial: $\det(A - \lambda I) = 0$

Eigenvalue equation: $A\mathbf{v} = \lambda\mathbf{v}$

Schrödinger equation (time-independent): $\hat{H}|\psi\rangle = E|\psi\rangle$

Dirac equation: $(i\gamma^\mu\partial_\mu - m)\psi = 0$

Klein-Gordon equation: $(\partial_\mu\partial^\mu + m^2)\phi = 0$

Maxwell equations in tensor form: $\partial_\mu F^{\mu\nu} = \mu_0 J^\nu$

Einstein field equations: $R_{\mu\nu} - \frac{1}{2}Rg_{\mu\nu} + \Lambda g_{\mu\nu} = \frac{8\pi G}{c^4}T_{\mu\nu}$

Schwarzschild metric: $ds^2 = -\left(1 - \frac{2GM}{c^2r}\right)dt^2 + \left(1 - \frac{2GM}{c^2r}\right)^{-1}dr^2 + r^2(d\theta^2 + \sin^2\theta d\phi^2)$

Boltzmann distribution: $P(E) = \frac{1}{Z}e^{-\beta E}$

Partition function: $Z = \sum_i e^{-\beta E_i}$

Bose-Einstein distribution: $f(E) = \frac{1}{e^{\beta(E-\mu)} - 1}$

First law: $dU = \delta Q - \delta W$

Second law: $dS \geq \frac{\delta Q}{T}$

#### Supported Features

- **Fractions**: ±\frac{numerator}{denominator}±
- **Superscripts and subscripts**: ±x^2±, ±x_1±, ±x^{2+3}±, ±x_{i+1}±
- **Square roots**: ±\sqrt{x}±, ±\sqrt[n]{x}±
- **Greek letters**: ±\alpha±, ±\beta±, ±\gamma±, ±\Delta±, ±\Omega±, etc.
- **Mathematical operators**: ±\times±, ±\div±, ±\pm±, ±\mp±, ±\leq±, ±\geq±, ±\neq±, ±\approx±, ±\equiv±
- **Arrows**: ±\rightarrow±, ±\leftarrow±, ±\leftrightarrow±, ±\Rightarrow±, ±\Leftarrow±, ±\Leftrightarrow±
- **Set theory**: ±\in±, ±\notin±, ±\subset±, ±\supset±, ±\cup±, ±\cap±, ±\emptyset±
- **Logical operators**: ±\land±, ±\lor±, ±\lnot±, ±\forall±, ±\exists±
- **Integrals and sums**: ±\int±, ±\sum±, ±\prod±, ±\lim±
- **Functions**: ±\sin±, ±\cos±, ±\tan±, ±\log±, ±\ln±, ±\exp±, ±\max±, ±\min±
- **Matrices**: ±\begin{matrix}...\end{matrix}±, ±\begin{pmatrix}...\end{pmatrix}±
- **Colours**: ±{\color{blue} ...}±, ±\textcolor{red}{...}±, theme colours only
- **Operator names**: ±\operatorname{argmax}±, ±\operatorname*{argmax}_x± (limits below), ±\mathop{...}±
- **Spacing**: ±\,±, ±\:±, ±\>±, ±\;±, ±\quad±, ±\qquad±, ±\kern1em±, ±\mkern18mu±, ±\hspace{1em}±, ±\phantom{x}±
- **Tags**: ±\tag{1}± is shown after the formula as written; ±\label± is accepted and ignored
- **Not supported**: ±\ref± and ±\eqref± (there is no equation numbering), and macro expansion (±\newcommand± and ±\def± are accepted but their definitions are not expanded)
- **Complex equations**: Schrödinger, Maxwell, Fourier transforms, etc.

### Diagrams

A ±± ±±±mermaid ±± code block is drawn as a diagram, on the server, as an SVG that follows the light and dark themes and needs no script. gnoweb draws a subset of [Mermaid](https://mermaid.js.org): sequence diagrams, pie charts, XY charts, timelines and kanban boards. Another diagram type, or a statement outside the subset, shows the block as code.

A diagram keeps its natural size, centered, and scrolls sideways when it is wider than the page, so its text stays the size of the page's.

#### Sequence diagrams

±±±±markdown
±±±mermaid
sequenceDiagram
    autonumber
    actor User
    participant D as r/gov/dao
    participant T as r/gov/treasury
    User->>D: Propose(cross, ...)
    D-->>User: proposal id
    Note over D: voting period<br/>7 days
    D->>T: Execute(cross)
    alt enough funds
        T-->>D: ok
    else not enough
        T--xD: panic
    end
±±±
±±±±

±±±mermaid
sequenceDiagram
    autonumber
    actor User
    participant D as r/gov/dao
    participant T as r/gov/treasury
    User->>D: Propose(cross, ...)
    D-->>User: proposal id
    Note over D: voting period<br/>7 days
    D->>T: Execute(cross)
    alt enough funds
        T-->>D: ok
    else not enough
        T--xD: panic
    end
±±±

#### Pie charts

±±±±markdown
±±±mermaid
pie showData
    title Votes on proposal #42
    "Yes" : 42
    "No" : 17
    "Abstain" : 5.5
±±±
±±±±

±±±mermaid
pie showData
    title Votes on proposal #42
    "Yes" : 42
    "No" : 17
    "Abstain" : 5.5
±±±

#### XY charts

±±±±markdown
±±±mermaid
xychart-beta
    title "Gas used per month"
    x-axis "2026" [jan, feb, mar, apr]
    y-axis "Gas (millions)" 0 --> 100
    bar [32, 51, 74, 40]
    line [30, 48, 70, 45]
±±±
±±±±

±±±mermaid
xychart-beta
    title "Gas used per month"
    x-axis "2026" [jan, feb, mar, apr]
    y-axis "Gas (millions)" 0 --> 100
    bar [32, 51, 74, 40]
    line [30, 48, 70, 45]
±±±

#### Timelines

±±±±markdown
±±±mermaid
timeline
    title gno.land
    section Testnets
        2022 : test1 : test2
        2024 : test4 : test5
    section Mainnet
        2025 : Beta mainnet
        2026 : v1.7
±±±
±±±±

±±±mermaid
timeline
    title gno.land
    section Testnets
        2022 : test1 : test2
        2024 : test4 : test5
    section Mainnet
        2025 : Beta mainnet
        2026 : v1.7
±±±

#### Kanban boards

±±±±markdown
±±±mermaid
kanban
  todo[To review]
    g1[Grant: IBC relayer]@{ ticket: G-12, assigned: 'alice', priority: 'High' }
  done[Paid]
    g2[Grant: audit of r/gov/dao]@{ priority: 'Low' }
±±±
±±±±

±±±mermaid
kanban
  todo[To review]
    g1[Grant: IBC relayer]@{ ticket: G-12, assigned: 'alice', priority: 'High' }
  done[Paid]
    g2[Grant: audit of r/gov/dao]@{ priority: 'Low' }
±±±

#### Width and title

To choose the width or the title, write the source in a ±<gno-mermaid>± block instead, with no code fence inside. Its ±width± attribute is ±fit± (shrunk to the container when wider, never enlarged) or ±full± (as wide as the container). Its ±title± attribute is drawn above the diagram, kanban boards included; a title statement in the source replaces it. Another attribute or value shows the source as code.

±±±markdown
<gno-mermaid width="fit" title="Treasury">
pie
    "Grants" : 60
    "Operations" : 40
</gno-mermaid>
±±±

<gno-mermaid width="fit" title="Treasury">
pie
    "Grants" : 60
    "Operations" : 40
</gno-mermaid>

## Future Enhancements

The markdown support in Gno is being actively developed. Future enhancements may include:

- Extended support for custom components
- Interactive elements specific to blockchain functions
- Rich rendering of on-chain data
- Better integration with Gno's package system

[Read more](https://github.com/gnolang/gno/issues/3255)

## Conclusion

Markdown on Gno provides a familiar syntax for developers who have experience with GitHub Flavored Markdown, while adding blockchain-specific extensions that make it more powerful in the context of the Gno platform.

As the Gno ecosystem grows, expect the markdown capabilities to expand accordingly, providing even richer formatting and interactive elements for documentation and user interfaces.

## See Also

For programmatic markdown generation using Go code, check out the [±p/moul/md± demo](/r/docs/moul_md) which demonstrates how to use the ±p/moul/md± package to generate markdown content in your Gno realms.
`
	output = strings.ReplaceAll(output, "±", "`")
	return output
}
