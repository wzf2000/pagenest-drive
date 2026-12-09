package ent

// Dialect returns the underlying SQL dialect name (for example "sqlite3" or "mysql").
func (c *Client) Dialect() string {
	if c == nil || c.driver == nil {
		return ""
	}
	return c.driver.Dialect()
}
