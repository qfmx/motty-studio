package document

// Draft is a window-thread snapshot safe to hand to a file worker.
type Draft struct {
	Value   string
	Endings []byte
	Format  Format
	Base    Version
}

// Save replaces Base, or creates the chosen path when saving as a new file.
func (d Draft) Save(newPath string) (Version, error) {
	data, err := d.Format.Encode(d.Value, d.Endings)
	if err != nil {
		return Version{}, err
	}
	if newPath != "" {
		return SaveAs(newPath, data)
	}
	return d.Base.Save(data)
}
