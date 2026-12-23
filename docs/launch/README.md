# Bộ nội dung ra mắt Probatio (open source)

Tài liệu gồm slogan, bài Facebook, tin Zalo và bản tiếng Anh, viết sẵn để copy và đăng.
Mọi chỗ `<...>` cần thay bằng thông tin thật trước khi đăng.

> **Trước khi đăng, cần làm xong 3 việc:**
> 1. **Chọn license** và thêm file `LICENSE` vào repo. Hiện repo **chưa có license**, nên về mặt pháp lý chưa ai được phép dùng lại code. Gợi ý: MIT hoặc Apache-2.0 nếu muốn nhiều người dùng và đóng góp; GPL-3.0 nếu muốn mọi bản sửa đổi cũng phải mở mã.
> 2. Đưa code lên GitHub rồi thay `<GITHUB_URL>` trong các bài dưới đây.
> 3. Ảnh minh hoạ nằm trong `images/`. Ảnh 01 và 02 chụp từ board thật của bạn (HelmLink, ESP-Drone). Ảnh 05 (tab Board thật) chụp trên HelmLink Rev C, nhưng các giá trị đọc chân là **giả lập**, vì lúc chụp chưa cắm ESP32 thật: nên chụp lại khi đã cắm board. Ảnh 06 (quá nhiệt) chụp trên board demo `examples/demo-board` với kịch bản trong `images/06-overheat-scenario.json`: motor 3 A, môi trường 50 °C (trong hộp kín), Q1 0.6 W và D3 0.75 W ở PWM 50 %. Ảnh này dùng thay được ảnh 02, vì ảnh 02 còn mang tên cũ BoardCheck. Nếu chưa muốn công khai thiết kế thì chụp lại bằng một board demo.

---

## 1. Slogan

**Câu chính (khuyên dùng):**

> **Qua DRC chưa chắc đã chạy. Probatio trước khi đặt mạch.**

**Châm ngôn Latin** (đang dùng ở footer app):

> *Probatio, non opinio.* Bằng chứng, không phải phỏng đoán.

**Các phương án khác:**

| Tiếng Việt | Tiếng Anh |
|---|---|
| Kiểm chứng trước khi đặt mạch. | Prove it before you fab it. |
| DRC bảo đúng luật. Probatio bảo có chạy không. | DRC says it's legal. Probatio says if it works. |
| Thấy điểm nghẽn trước khi thấy khói. | Find the bottleneck before you find the smoke. |
| Đặt mạch một lần, chạy ngay lần đầu. | Order once. Works first time. |
| Mô phỏng nguồn và nhiệt cho mạch KiCad, miễn phí, mã nguồn mở. | Free, open-source power & thermal checks for KiCad boards. |

**Mô tả ngắn** (cho bio GitHub, Facebook Page, tiêu đề link):

> Probatio: công cụ mã nguồn mở kiểm tra PCB sau DRC. Đối chiếu BOM/Gerber với PCB, mô phỏng sụt áp, điểm nghẽn dòng và nhiệt độ, xem board 3D. Hỗ trợ KiCad, Altium, EasyEDA.

---

## 2. Bài Facebook (bài chính, tiếng Việt)

*Dùng cho trang cá nhân hoặc các group về điện tử, vi điều khiển, KiCad, ESP32/Arduino, thiết kế PCB.
Đính kèm ảnh 01 và 02 (hoặc ghép thành album 4 ảnh).*

```text
🔥 Mạch qua DRC rồi, đặt về vẫn nóng ran, sụt áp, reset lung tung?

Mình từng như vậy. ERC/DRC chỉ cho biết bản vẽ đúng LUẬT, không cho biết mạch có CHẠY ỔN không. Có lần board ESP32 điều khiển 4 motor của mình qua DRC với 0 lỗi, nhưng đoạn track ra motor chỉ rộng 0.15 mm mà phải gánh 6 A. Không phần mềm nào cảnh báo trước.

Vì thế mình viết Probatio và hôm nay mở mã nguồn cho mọi người dùng miễn phí 🎉

👉 Probatio (tiếng Latin: "sự kiểm chứng") là công cụ kiểm tra mạch SAU DRC, TRƯỚC KHI đặt hàng:

✅ Đối chiếu BOM ↔ PCB ↔ Gerber: thiếu linh kiện trong BOM, lệch footprint, Gerber xuất từ bản cũ, lỗi "Plot on all layers" làm mọi lớp giống hệt nhau
⚡ Mô phỏng sụt áp DC trên đúng lớp đồng của bạn (track, via, vùng đồng, thermal relief), tính cả nảy GND
🔥 Tìm điểm nghẽn dòng: chỗ nào quá A/mm², via nào gánh quá tải, nóng thêm bao nhiêu độ theo IPC-2221
🌡️ Bản đồ nhiệt của board, nhiệt độ junction từng IC so với định mức
🏭 Kiểm tra DFM theo năng lực JLCPCB / PCBWay: track, lỗ khoan, vành khuyên, khoảng cách mép
🧊 Xem board 3D với model linh kiện thật từ thư viện KiCad, click vào linh kiện để xem nhiệt độ
🔌 Tự nhận ra ESP32 DevKit cắm trên 2 hàng header, tính luôn tải 5V và giới hạn LDO 3V3
🧪 Cắm USB vào ESP32 là test được board thật ngay trên trình duyệt: chạy bring-up từng bước, đọc/bật từng chân theo tên net, đọc ADC, quét I2C, chạy thử motor có ARM và nút DỪNG
📦 Nhận file KiCad, Altium (.PcbDoc), EasyEDA Std/Pro; hoặc chỉ cần Gerber + BOM
🇻🇳 Giao diện tiếng Việt / English, có hướng dẫn xuất file từ KiCad từng bước

🛠 Cài 1 lệnh bằng Docker, chạy trên máy của bạn, file thiết kế không gửi đi đâu cả:
docker compose up -d
Mở http://localhost:8080 là dùng được.

Có cả bản dòng lệnh để chạy trong CI: thiếu luật là pipeline báo đỏ trước khi file tới tay nhà mạch.

📌 Mã nguồn: <GITHUB_URL>
Go + React + SQLite, license <LICENSE>.

Đây là bản đầu tiên, còn nhiều chỗ để làm tốt hơn. Kết quả nhiệt là ước lượng (±20–30%) dùng để xếp hạng rủi ro, không thay được đo thực tế. Mình rất cần mọi người:
🙏 Thử với board của mình và báo lại kết quả có đúng không
🙏 Gửi file Altium/EasyEDA mẫu để mình kiểm tra phần nhập
🙏 Góp ý, mở issue, gửi PR, hoặc đơn giản là thả ⭐ cho repo

Qua DRC chưa chắc đã chạy. Probatio trước khi đặt mạch! 🚀

#Probatio #PCB #KiCad #ESP32 #Arduino #DienTu #ThietKeMach #OpenSource #JLCPCB #IoT
```

### Bài ngắn (để chia sẻ lại hoặc bình luận dưới bài của người khác)

```text
Ai làm mạch KiCad/Altium/EasyEDA thử Probatio nhé: công cụ mã nguồn mở kiểm tra mạch sau DRC. Có mô phỏng sụt áp, điểm nghẽn dòng, nhiệt độ, đối chiếu BOM/Gerber và xem board 3D. Chạy local bằng Docker, miễn phí, giao diện tiếng Việt.
Qua DRC chưa chắc đã chạy. Probatio trước khi đặt mạch!
👉 <GITHUB_URL>
```

### Bình luận ghim (trả lời trước các câu hỏi hay gặp)

```text
📌 Hỏi nhanh:
• Có mất phí không? Không, mã nguồn mở, license <LICENSE>.
• File thiết kế có bị gửi lên mạng không? Không, chạy hoàn toàn trên máy bạn bằng Docker.
• Dùng KiCad bản nào? KiCad 5–10. Altium/EasyEDA được chuyển qua KiCad 10 (cần image "kicad").
• Có thay được mô phỏng chuyên nghiệp không? Không. Đây là ước lượng bậc một để phát hiện lỗi sớm và so sánh các phiên bản, không thay cho SI/PI hay camera nhiệt.
• Báo lỗi ở đâu? Issues trên GitHub: <GITHUB_URL>/issues
```

---

## 3. Zalo

Zalo không hiển thị markdown, link dài dễ bị cắt và người đọc thường lướt rất nhanh. Vì vậy bài Zalo cần **ngắn, xuống dòng nhiều, link để cuối**.

### Tin nhắn cho nhóm/cộng đồng Zalo

```text
Chào cả nhóm 👋

Mình vừa mở mã nguồn Probatio, công cụ kiểm tra mạch PCB SAU DRC, trước khi đặt hàng:

⚡ Mô phỏng sụt áp, tìm track/via bị quá dòng
🌡️ Bản đồ nhiệt, nhiệt độ từng IC
✅ Đối chiếu BOM - PCB - Gerber, kiểm tra theo năng lực JLCPCB
🧊 Xem board 3D có linh kiện thật
🔌 Cắm USB test board thật ngay trên trình duyệt
📦 Nhận file KiCad, Altium, EasyEDA

Miễn phí, chạy trên máy mình bằng Docker, giao diện tiếng Việt.

"Qua DRC chưa chắc đã chạy. Probatio trước khi đặt mạch."

Anh em nào làm mạch thử giúp mình và góp ý nhé, cảm ơn nhiều 🙏
👉 <GITHUB_URL>
```

### Tin nhắn riêng cho bạn bè / đồng nghiệp

```text
Ê, mình vừa làm xong một tool mã nguồn mở để kiểm tra mạch trước khi đặt: mô phỏng sụt áp, quá dòng, nhiệt độ, xem 3D. Bạn có board KiCad/EasyEDA nào thì chạy thử giúp mình xem kết quả có khớp thực tế không nhé 🙏
<GITHUB_URL>
```

### Bài Zalo OA / Nhật ký Zalo (dài hơn một chút, kèm 2–3 ảnh)

```text
🚀 PROBATIO: KIỂM CHỨNG MẠCH TRƯỚC KHI ĐẶT

Qua DRC chưa chắc đã chạy.

Probatio là công cụ mã nguồn mở giúp người làm điện tử phát hiện lỗi mà DRC không thấy:

1️⃣ Sụt áp tới từng IC, tính trên đúng lớp đồng của mạch
2️⃣ Track, via bị quá dòng và nóng thêm bao nhiêu độ
3️⃣ Nhiệt độ từng linh kiện so với định mức
4️⃣ BOM và Gerber có khớp với PCB không
5️⃣ Board 3D với linh kiện thật, click để xem chi tiết
6️⃣ Cắm USB vào ESP32 để test board thật: đọc/bật từng chân theo tên net, ADC, I2C, chạy motor có giới hạn an toàn

Hỗ trợ KiCad, Altium, EasyEDA. Giao diện tiếng Việt.
Miễn phí, chạy trên máy cá nhân, không gửi file đi đâu.

Mã nguồn và hướng dẫn cài đặt:
<GITHUB_URL>
```

---

## 4. Bản tiếng Anh (group quốc tế, LinkedIn, Reddit r/KiCad, Hacker News)

```text
DRC says your board is legal. It doesn't say it works.

I built Probatio, an open-source tool that checks a PCB after DRC and before you order it:

• BOM ↔ PCB ↔ Gerber cross-checks (stale Gerbers, missing parts, "plot on all layers" mistakes)
• DC IR-drop on your real copper (tracks, vias, pours, thermal reliefs), including ground bounce
• Current bottlenecks: A/mm² and IPC-2221 temperature rise per track and via
• Steady-state thermal map and per-part junction temperature
• DFM against JLCPCB / PCBWay capabilities
• Realistic 3D view using the KiCad 3D library
• Test the real board from the browser over USB (Web Serial): step-by-step ESP32 bring-up, drive and read each pin by net name, ADC, I2C scan, motor PWM behind ARM with a STOP button
• KiCad, Altium (.PcbDoc) and EasyEDA Std/Pro input, or Gerber + BOM only
• English / Vietnamese UI, Docker one-liner, CLI for CI

It found a 0.15 mm trace carrying 6 A on one of my own boards that passed DRC with zero errors.

Results are first-order estimates meant to rank risk, not a replacement for measurement. Feedback, real-world comparisons and sample Altium/EasyEDA files are very welcome.

Code: <GITHUB_URL> (<LICENSE>)
Probatio, non opinio. Proof, not opinion.
```

---

## 5. Gợi ý khi đăng

- **Ảnh:** ảnh đầu tiên quyết định người xem có dừng lại hay không. Dùng `01-3d-board.png` (board 3D) hoặc `02-bottleneck-vi.png` (cảnh báo track quá dòng bằng tiếng Việt). Dùng `05-real-board-vi.png` (điều khiển chân board thật qua USB) cho bài giới thiệu tính năng test phần cứng. Dùng `06-overheat-vi.png` (track 0.3 mm gánh 3 A nóng thêm +122 °C, D3 chỉ còn dư 7 °C) cho câu chuyện "qua DRC vẫn quá nhiệt". Một GIF ngắn xoay board 3D hoặc bật/tắt chế độ nhiệt sẽ thu hút hơn ảnh tĩnh.
- **Nơi đăng:** trang cá nhân trước, sau đó các group về điện tử, vi điều khiển, KiCad, ESP32/Arduino, IoT, thiết kế PCB. Đọc luật từng group trước, nhiều group chỉ cho đăng giới thiệu sản phẩm vào ngày nhất định.
- **Thời điểm:** tối các ngày trong tuần (20h–22h) hoặc sáng cuối tuần thường có nhiều người đọc trong các group kỹ thuật.
- **Đừng đăng cùng một bài vào nhiều group trong vài phút.** Facebook dễ đánh dấu là spam. Hãy cách nhau vài tiếng và sửa câu mở đầu cho hợp từng group.
- **Trả lời bình luận trong 1–2 giờ đầu** để bài được đẩy lên. Người góp ý tiêu cực thường là người hiểu chuyên môn, nên cảm ơn và ghi nhận thành issue.
- **Trung thực về giới hạn:** nói rõ kết quả nhiệt là ước lượng, và phần nhập Altium/EasyEDA chưa được thử với nhiều board thật. Cộng đồng kỹ thuật đánh giá cao điều này hơn là quảng cáo quá đà.
- **Lời kêu gọi cụ thể:** xin board thật để so với đo đạc, xin file Altium/EasyEDA mẫu, xin ⭐. Những yêu cầu cụ thể dễ được đáp ứng hơn câu chung chung như "mọi người ủng hộ nhé".
