-- DML only: runs inside one transaction together with the history row.
INSERT INTO customers (email, full_name) VALUES
  ('an@example.com', 'Nguyễn Văn An'),
  ('binh@example.com', 'Trần Thị Bình');
