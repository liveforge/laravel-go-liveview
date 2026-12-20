package ui

// fieldMessage is a form field's error: the one its caller gave, else
// formError, the form's error for its name, unless noError.
func fieldMessage(given string, noError bool, formError string) string {
	if given != "" || noError {
		return given
	}
	return formError
}

// fieldID is a field's id: the one given, else one made from its name.
func fieldID(id, prefix, name string) string {
	if id != "" {
		return id
	}
	if name != "" {
		return prefix + name
	}
	return ""
}
