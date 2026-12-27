package store

import "database/sql"

func scanRows(rows *sql.Rows, consume func(*sql.Rows) error) error {
	defer rows.Close()
	for rows.Next() {
		if err := consume(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}
