resource "aws_instance" "web" {
  ami           = "ami-123"
  instance_type = "t3.micro"
  provisioner "remote-exec" {
    inline = ["sudo apt-get update"]
  }
}
