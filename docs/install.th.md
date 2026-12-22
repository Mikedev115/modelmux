# การติดตั้ง modelmux

ทุกไฟล์ด้านล่างอยู่ใน [release ล่าสุด](https://github.com/Mikedev115/modelmux/releases/latest) เลือกไฟล์ของเครื่องคุณ:

| ไฟล์ | สำหรับ |
|:--|:--|
| `modelmux-setup.exe` | Windows 10/11 แบบ amd64: ตัวติดตั้งสำหรับผู้ใช้ปัจจุบัน |
| `modelmux-windows-amd64.exe` | Windows แบบ amd64: ตัวโปรแกรมอย่างเดียว ไม่ติดตั้งอะไร |
| `modelmux_<version>_amd64.deb` | Debian และ Ubuntu แบบ amd64 |
| `modelmux-linux-amd64-portable.tar.gz` | Linux ใดก็ได้แบบ amd64: โฟลเดอร์เดียวที่เป็นของคุณ |
| `modelmux-linux-amd64`, `modelmux-linux-arm64` | Linux ใดก็ได้: ตัวโปรแกรมอย่างเดียว |
| `modelmux-darwin-arm64` | macOS บน Apple silicon |
| `modelmux-darwin-amd64` | macOS บน Intel |
| `SHA256SUMS.txt` | checksum ของทุกไฟล์ข้างต้น |

modelmux ไม่ได้มาพร้อมโมเดลหรือเซิร์ฟเวอร์โมเดล ติดตั้ง [Ollama](https://ollama.com) หรือเตรียม `llama-server` กับไฟล์ GGUF ไว้ก่อน

## Windows

รัน `modelmux-setup.exe` มันติดตั้งลง `%LOCALAPPDATA%\Programs\modelmux` โดยไม่ต้องใช้สิทธิ์ผู้ดูแล เพิ่มโฟลเดอร์นั้นลง PATH **ของผู้ใช้** และเพิ่มรายการใน ตั้งค่า → แอป

ตัวติดตั้งยังไม่ได้เซ็นลายเซ็นดิจิทัล SmartScreen จึงขึ้นว่า "Windows protected your PC" ให้เทียบ checksum ก่อน (ดู *ตรวจไฟล์ที่ดาวน์โหลด* ด้านล่าง) แล้วเลือก **More info** → **Run anyway**

หลังติดตั้งให้เปิดเทอร์มินัล**ใหม่**; หน้าต่างที่เปิดอยู่ก่อนยังไม่มี PATH ใหม่

- ติดตั้งแบบเงียบ: `modelmux-setup.exe /S` เติม `/D=<folder>` ไว้ท้ายสุดโดยไม่ใส่เครื่องหมายคำพูดเพื่อเลือกโฟลเดอร์อื่น
- ถอน: ตั้งค่า → แอป → modelmux หรือ `"%LOCALAPPDATA%\Programs\modelmux\uninstall.exe" /S`
- hub ที่รันจากโฟลเดอร์นี้ต้องหยุดก่อน; ตัวติดตั้งจะบอกและรอ

## Debian และ Ubuntu

```sh
sudo apt install ./modelmux_0.5.0_amd64.deb
modelmux version
```

แพ็กเกจวางโปรแกรมเดียวใน `/usr/bin` และไม่ต้องใช้อะไรเพิ่ม ถอนด้วย `sudo apt remove modelmux`

## Linux อื่น ๆ

```sh
curl -LO https://github.com/Mikedev115/modelmux/releases/latest/download/modelmux-linux-amd64-portable.tar.gz
tar -xzf modelmux-linux-amd64-portable.tar.gz
./modelmux/modelmux version
```

โฟลเดอร์นี้เป็นของคุณ: วางไว้ที่ไหนก็ได้ ลบทิ้งเมื่ออยากถอน modelmux บน arm64 ให้ดาวน์โหลด `modelmux-linux-arm64` แทน แล้วทำให้รันได้ด้วย `chmod +x` โปรแกรมเป็นแบบ static จึงใช้ได้กับทุก distribution

## macOS

```sh
curl -Lo modelmux https://github.com/Mikedev115/modelmux/releases/latest/download/modelmux-darwin-arm64
chmod +x modelmux
./modelmux version
```

เครื่อง Mac ที่เป็น Intel ใช้ `modelmux-darwin-amd64` ไฟล์ที่ดาวน์โหลดผ่านเบราว์เซอร์จะถูกกักไว้เพราะยังไม่ได้เซ็น; `xattr -d com.apple.quarantine modelmux` ปลดออกได้หลังเทียบ checksum แล้ว

## เริ่มครั้งแรก

```sh
modelmux init
modelmux -config hub.json
```

`init` เขียน `hub.json` ในโฟลเดอร์ปัจจุบัน โดยมี Ollama บนเครื่องนี้เป็น backend เดียว คำสั่งที่สองให้บริการจนกด Ctrl-C เปิด `http://127.0.0.1:11435/` เพื่อใช้เว็บ UI และชี้ client แบบ OpenAI ตัวไหนก็ได้มาที่ `http://127.0.0.1:11435/v1` ถ้าไม่มีโมเดลขึ้นมา `modelmux doctor` จะบอกว่าขาดอะไร

ไม่มีอะไรเริ่มเองตอนเปิดเครื่อง: ไม่ได้ติดตั้ง Windows service หรือ systemd unit

## ตรวจไฟล์ที่ดาวน์โหลด

เทียบไฟล์กับบรรทัดของมันใน `SHA256SUMS.txt`

บน Windows:

```powershell
Get-FileHash modelmux-setup.exe -Algorithm SHA256
```

บน Linux ในโฟลเดอร์ที่มีไฟล์ดาวน์โหลดและ `SHA256SUMS.txt`:

```sh
sha256sum --check --ignore-missing SHA256SUMS.txt
```

บน macOS:

```sh
shasum -a 256 modelmux
```

## อัปเดต

modelmux ไม่อัปเดตตัวเอง หยุด hub ติดตั้งไฟล์ใหม่ทับของเดิมด้วยวิธีเดียวกัน แล้วเริ่ม hub อีกครั้ง `hub.json`, ไฟล์ `.metrics.jsonl` ของมัน และโฟลเดอร์ `rag` อยู่ในที่ที่คุณเก็บไว้; การติดตั้งและถอน modelmux ไม่เคยแตะต้องสิ่งเหล่านี้

## บิลด์เอง

```sh
go build -o modelmux ./cmd/modelmux
```

ต้องใช้แค่ Go ส่วนตัวติดตั้งบิลด์ด้วยสคริปต์ใน `installer/` ซึ่งอธิบายไว้ใน [`installer/README.md`](../installer/README.md)
