import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { useI18n } from '../i18n'
import { Card } from '../ui'

// The guide is long-form prose, so each language is written out in full rather than
// assembled from dictionary keys.

type Section = { id: string; title: string; body: ReactNode }

const K = ({ children }: { children: ReactNode }) => <kbd className="rounded border border-slate-300 bg-slate-50 px-1 py-0.5 font-mono text-[11px] text-slate-700">{children}</kbd>
const P = ({ children }: { children: ReactNode }) => <span className="rounded bg-indigo-50 px-1 py-0.5 font-medium text-indigo-800">{children}</span>
const Code = ({ children }: { children: ReactNode }) => <pre className="overflow-x-auto rounded-lg bg-slate-900 px-3 py-2 font-mono text-xs leading-relaxed text-slate-100">{children}</pre>
const Steps = ({ children }: { children: ReactNode }) => <ol className="list-decimal space-y-1.5 pl-5">{children}</ol>
const Note = ({ children }: { children: ReactNode }) => <div className="rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-amber-900">{children}</div>

const cliExport = `# KiCad 8–10 command line (same result as the menus below)
kicad-cli pcb export gerbers --output fab/ \\
  --layers F.Cu,B.Cu,F.Paste,B.Paste,F.SilkS,B.SilkS,F.Mask,B.Mask,Edge.Cuts board.kicad_pcb
kicad-cli pcb export drill --output fab/ --format excellon \\
  --excellon-separate-th --generate-map board.kicad_pcb
kicad-cli sch export bom --output fab/bom.csv \\
  --fields 'Reference,Value,Footprint,\${QUANTITY},MPN,LCSC,\${DNP}' \\
  --labels 'Reference,Value,Footprint,Qty,MPN,LCSC,DNP' \\
  --group-by Value,Footprint board.kicad_sch
cd fab && zip ../gerbers.zip *.g* *.drl *.gbrjob`

const scenarioJSON = `{
  "ambientC": 35,
  "rails": [{ "net": "+BATT", "voltage": 12, "source": ["J1"], "maxDropPct": 3, "maxCurrentA": 5 }],
  "regulators": [{ "ref": "U1", "inNet": "+BATT", "outNet": "+5V", "returnNet": "GND", "type": "switching", "efficiency": 0.85 }],
  "loads": [
    { "ref": "J2", "net": "+5V", "returnNet": "GND", "currentA": 0.35 },
    { "ref": "J9", "net": "/VSERVO", "returnNet": "GND", "currentA": 1.2 }
  ],
  "parts": [{ "ref": "U1", "thetaJB": 10, "maxTempC": 125 }]
}`

function sectionsEn(): Section[] {
  return [
    {
      id: 'what',
      title: 'What Probatio checks',
      body: (
        <>
          <p>ERC and DRC show that the design follows its own rules. <b>Probatio</b> (Latin: <i>test, proof</i>) checks whether the board will actually work and can be built:</p>
          <ul className="list-disc space-y-1 pl-5">
            <li><b>BOM ↔ PCB</b>: missing or extra parts, value and footprint mismatches, DNP, missing MPN/LCSC.</li>
            <li><b>Gerber ↔ PCB</b>: layer set, outline size, via/hole counts, layers that are identical copies, design rules vs. the fab's capability.</li>
            <li><b>DFM</b>: track width, drill, annular ring, copper or holes near the edge, courtyard collisions, nets split into islands.</li>
            <li><b>DC power</b>: voltage drop (IR drop) to every load on the real copper, including ground bounce, and the current bottlenecks (A/mm², IPC-2221 temperature rise).</li>
            <li><b>Thermal</b>: steady-state heat map of the board, and each part's junction temperature against its rating.</li>
          </ul>
        </>
      ),
    },
    {
      id: 'workflow',
      title: 'Workflow',
      body: (
        <Steps>
          <li>Create a <P>project</P> for the board.</li>
          <li>Upload a <P>revision</P>: the <K>.kicad_pcb</K> (required), the BOM CSV and the Gerber/drill zip (optional but recommended).</li>
          <li>The first run uses an <b>inferred operating point</b>. Rails come from net names (<K>+5V</K>, <K>3V3</K>, <K>+BATT</K>), the input connector and the regulators. Typical currents are assumed, and ESP32 DevKits plugged into two header rows are recognised. Everything that was guessed is listed in a yellow banner.</li>
          <li>Open <P>Operating scenario</P> and enter the real values: supply voltage and source, the current of each load (motors, servos, LEDs, modules), the regulator type, the ambient temperature and airflow. Then press <P>Run simulation</P>.</li>
          <li>Fix the <b>errors</b> first, then review the <b>warnings</b>. Click a marker on the board, or a part in the 3D view, to see the details.</li>
          <li>After changing the PCB, upload a new revision. Under <P>Runs</P> → <P>compare</P> you can see what was resolved, what is new and what is still open.</li>
        </Steps>
      ),
    },
    {
      id: 'export',
      title: 'Exporting the files from KiCad',
      body: (
        <div className="space-y-4">
          <Note>Before exporting, open the PCB editor and run <K>Edit → Fill All Zones</K> (<K>B</K>), then <K>Inspect → Design Rules Checker</K>, and save the file. Probatio reads the zone fills that are stored in the file.</Note>
          <div>
            <h4 className="mb-1 font-semibold">1. PCB file</h4>
            <p>Upload <K>&lt;project&gt;.kicad_pcb</K> from the project folder as it is (KiCad 5–10). Footprint 3D models are taken from the KiCad library on the server.</p>
          </div>
          <div>
            <h4 className="mb-1 font-semibold">2. Gerber</h4>
            <Steps>
              <li>PCB editor → <K>File → Fabrication Outputs → Gerbers (.gbr)…</K></li>
              <li>Output directory: <K>fab/</K>. Layers: <K>F.Cu, B.Cu</K> (plus <K>In*.Cu</K> if you have them), <K>F/B.Paste, F/B.Silkscreen, F/B.Mask, Edge.Cuts</K>.</li>
              <li>Check <b>Use extended X2 format</b>, <b>Include netlist attributes</b> and <b>Generate Gerber job file</b>. Probatio uses these attributes to tell pads from vias and to read the design rules.</li>
              <li>Leave <b>Plot on All Layers</b> empty unless you really need it. If something is set there, the same pads and drawings end up on every layer.</li>
              <li>Press <K>Plot</K>.</li>
            </Steps>
          </div>
          <div>
            <h4 className="mb-1 font-semibold">3. Drill files</h4>
            <Steps>
              <li>In the same dialog press <K>Generate Drill Files…</K></li>
              <li>Format <b>Excellon</b>, units <b>mm</b>, <b>PTH and NPTH in separate files</b>, origin <b>Absolute</b> (the same origin as the Gerbers).</li>
              <li>Press <K>Generate Drill File</K>, then zip everything in <K>fab/</K> (<K>.gbr/.gtl/.gbl/…</K>, <K>.drl</K>, <K>.gbrjob</K>) and upload the zip.</li>
            </Steps>
          </div>
          <div>
            <h4 className="mb-1 font-semibold">4. BOM (CSV)</h4>
            <Steps>
              <li>Schematic editor → <K>Tools → Generate Bill of Materials…</K> (KiCad 8+).</li>
              <li>Fields: <K>Reference</K>, <K>Value</K>, <K>Footprint</K>, <K>Qty</K>, and if you have them <K>MPN</K> / <K>LCSC</K> and <K>DNP</K>.</li>
              <li>Group by Value + Footprint. Use the <b>CSV</b> preset with a comma delimiter, then <K>Export</K>.</li>
            </Steps>
            <p className="mt-1">Accepted designator column names: <K>Reference</K>, <K>Refs</K>, <K>Designator</K>, <K>Ref</K>…; ranges like <K>R1-R4</K> and lists like <K>C3,C10</K> work. JLCPCB's BOM format is accepted as is.</p>
          </div>
          <div>
            <h4 className="mb-1 font-semibold">Command line (CI)</h4>
            <Code>{cliExport}</Code>
          </div>
        </div>
      ),
    },
    {
      id: 'other-eda',
      title: 'Altium Designer, EasyEDA and fab-only checks',
      body: (
        <div className="space-y-3">
          <p>The PCB field also accepts boards from other tools. The server converts them to KiCad with <K>kicad-cli pcb import</K> (KiCad 10), keeps the original file, and then runs the full analysis. This needs the <K>kicad</K> Docker image. The slim image only accepts KiCad files.</p>
          <ul className="list-disc space-y-1 pl-5">
            <li><b>Altium Designer</b>: upload the <K>.PcbDoc</K> (binary format). BOM: <K>Reports → Bill of Materials</K>, export as <b>CSV</b> (the <K>Comment</K> column is read as the value; <K>Manufacturer Part Number 1</K> as MPN). Gerbers: <K>File → Fabrication Outputs → Gerber Files</K> + <K>NC Drill Files</K>; the <K>.TXT</K> drill files, <K>.GKO</K>/<K>.GM1</K> outline and inch/mm formats are understood.</li>
            <li><b>EasyEDA Std</b>: <K>Document → Export → EasyEDA Source</K> (the PCB <K>.json</K>, or the zip). <b>EasyEDA Pro</b>: <K>File → Save As</K> / export the project as <K>.epro</K>. BOM: <K>Export → BOM</K>. The UTF-16, tab-separated file with <K>Name</K>/<K>Manufacturer Part</K>/<K>Supplier Part</K> columns is read as it is. Gerber: <K>Fabrication → PCB Fabrication File (Gerber)</K>, upload the zip.</li>
            <li>After the import, compare the board view with your design. Polygon pours, keep-outs and custom pad shapes are where imports usually differ. Footprints from these tools have no KiCad 3D model, so they are drawn as boxes. Importer warnings are listed as findings.</li>
          </ul>
          <p><b>Fab-only check</b>: leave the PCB empty and upload only the Gerber/drill zip and/or the BOM. You get the fabrication checks (missing or duplicate layers, outline, drill and track limits, design rules, plated/non-plated holes) and the BOM checks. Power and thermal simulation need the PCB.</p>
        </div>
      ),
    },
    {
      id: 'scenario',
      title: 'Describing the operating scenario',
      body: (
        <div className="space-y-2">
          <ul className="list-disc space-y-1 pl-5">
            <li><b>Rail</b>: net, voltage and <b>source</b>, meaning where current enters (a part <K>J1</K> or one pin <K>J1.2</K>). <K>maxDropPct</K> is the allowed drop. <K>maxCurrentA</K> is what the source can deliver.</li>
            <li><b>Load</b>: the part, the net it draws from, the return net and the current. For a low-side MOSFET that switches a motor, leave the supply net empty and only give the return net.</li>
            <li><b>Regulator</b>: <K>linear</K> heat = (Vin−Vout)·I. <K>switching</K> heat = Pout·(1/η−1). <K>switch</K> (load switch/MOSFET) heat = I²·Ron.</li>
            <li><b>Parts</b>: datasheet power, θJB and maximum temperature. These are more accurate than the built-in defaults.</li>
            <li>For motors and servos, enter the <b>average current under load</b> to judge temperature, and the <b>stall current</b> as a worst case for traces and voltage drop.</li>
          </ul>
          <p>The same scenario can be passed to the CLI as JSON:</p>
          <Code>{scenarioJSON}</Code>
        </div>
      ),
    },
    {
      id: 'read',
      title: 'Reading the results',
      body: (
        <ul className="list-disc space-y-1 pl-5">
          <li><b>Pass</b>: no errors or warnings. <b>Review</b>: warnings only. <b>Fail</b>: at least one error. The score drops 15 points per error, 4 per warning and 1 per info.</li>
          <li><b>Current bottleneck</b>: a conductor above ~35 A/mm², or above the IPC-2221 10 °C current, will heat up and drop voltage. Widen it, add a copper pour or parallel vias.</li>
          <li><b>3D view</b>: <P>Realistic</P> uses the real KiCad STEP models. <P>Temperature</P> overlays the heat map and tints parts by junction temperature. Parts without a library model are drawn as boxes.</li>
          <li>The thermal results are first-order estimates (±20–30 %). Use them to rank risks and compare revisions, and confirm with a thermal camera or thermocouple.</li>
        </ul>
      ),
    },
    {
      id: 'cli',
      title: 'Command line and CI',
      body: (
        <Code>{`docker run --rm -v "$PWD:/w" -w /w probatio probatio \\
  -pcb board.kicad_pcb -bom fab/bom.csv -gerber gerbers.zip -scenario scenario.json
# exit code: 0 pass · 1 review · 2 fail · 3 input error`}</Code>
      ),
    },
  ]
}

function sectionsVi(): Section[] {
  return [
    {
      id: 'what',
      title: 'Probatio kiểm tra những gì',
      body: (
        <>
          <p>ERC/DRC chỉ cho biết thiết kế tuân theo luật của chính nó. <b>Probatio</b> (tiếng Latin: <i>sự thử nghiệm, kiểm chứng</i>) trả lời câu hỏi board có thật sự hoạt động và sản xuất được không:</p>
          <ul className="list-disc space-y-1 pl-5">
            <li><b>BOM ↔ PCB</b>: thiếu/thừa linh kiện, lệch giá trị và footprint, DNP, thiếu MPN/LCSC.</li>
            <li><b>Gerber ↔ PCB</b>: đủ lớp, kích thước viền, số via/lỗ khoan, lớp bị trùng nội dung, luật thiết kế so với khả năng nhà sản xuất.</li>
            <li><b>DFM</b>: độ rộng track, lỗ khoan, vành khuyên, đồng/lỗ gần mép, courtyard chồng nhau, net bị tách đảo.</li>
            <li><b>Nguồn DC</b>: sụt áp (IR drop) tới từng tải trên đồng thật, tính cả nảy GND; điểm nghẽn dòng (A/mm², độ tăng nhiệt IPC-2221).</li>
            <li><b>Nhiệt</b>: bản đồ nhiệt ổn định của board và nhiệt độ junction từng linh kiện so với định mức.</li>
          </ul>
        </>
      ),
    },
    {
      id: 'workflow',
      title: 'Quy trình sử dụng',
      body: (
        <Steps>
          <li>Tạo <P>dự án</P> cho board.</li>
          <li>Tải lên một <P>phiên bản</P>: file <K>.kicad_pcb</K> (bắt buộc), BOM CSV và file zip Gerber/khoan (không bắt buộc nhưng nên có).</li>
          <li>Lần chạy đầu dùng <b>điểm làm việc được suy đoán</b>: rail suy ra từ tên net (<K>+5V</K>, <K>3V3</K>, <K>+BATT</K>), connector cấp nguồn và các bộ ổn áp; dòng tải lấy giá trị điển hình; ESP32 DevKit cắm vào 2 hàng header được nhận diện tự động. Mọi giá trị đoán đều hiện trong khung vàng.</li>
          <li>Vào <P>Kịch bản vận hành</P> để nhập giá trị thật: điện áp và điểm cấp nguồn, dòng từng tải (motor, servo, LED, module), loại bộ ổn áp, nhiệt độ môi trường và luồng gió. Sau đó bấm <P>Chạy mô phỏng</P>.</li>
          <li>Sửa các <b>lỗi</b> trước, rồi xem các <b>cảnh báo</b>. Click điểm đánh dấu trên board hoặc linh kiện trong 3D để xem chi tiết.</li>
          <li>Sửa PCB xong thì tải lên phiên bản mới. Ở <P>Các lần chạy</P> → <P>so sánh</P> sẽ thấy lỗi nào đã khắc phục, lỗi nào mới phát sinh, lỗi nào vẫn còn.</li>
        </Steps>
      ),
    },
    {
      id: 'export',
      title: 'Xuất file từ KiCad',
      body: (
        <div className="space-y-4">
          <Note>Trước khi xuất file: mở PCB Editor, chạy <K>Edit → Fill All Zones</K> (<K>B</K>) rồi <K>Inspect → Design Rules Checker</K>, sau đó lưu file. Probatio đọc phần vùng đồng đã được đổ sẵn trong file.</Note>
          <div>
            <h4 className="mb-1 font-semibold">1. File PCB</h4>
            <p>Tải nguyên file <K>&lt;tên-dự-án&gt;.kicad_pcb</K> trong thư mục dự án (KiCad 5–10). Model 3D của footprint lấy từ thư viện KiCad trên server.</p>
          </div>
          <div>
            <h4 className="mb-1 font-semibold">2. Gerber</h4>
            <Steps>
              <li>PCB Editor → <K>File → Fabrication Outputs → Gerbers (.gbr)…</K></li>
              <li>Thư mục xuất: <K>fab/</K>. Các lớp: <K>F.Cu, B.Cu</K> (thêm <K>In*.Cu</K> nếu board nhiều lớp), <K>F/B.Paste, F/B.Silkscreen, F/B.Mask, Edge.Cuts</K>.</li>
              <li>Bật <b>Use extended X2 format</b>, <b>Include netlist attributes</b> và <b>Generate Gerber job file</b>. Probatio dùng các thuộc tính này để phân biệt pad với via và đọc luật thiết kế.</li>
              <li>Để trống mục <b>Plot on All Layers</b> nếu không thật sự cần. Đặt gì vào đó thì cùng một bộ pad/hình vẽ sẽ xuất hiện trên mọi lớp.</li>
              <li>Bấm <K>Plot</K>.</li>
            </Steps>
          </div>
          <div>
            <h4 className="mb-1 font-semibold">3. File khoan</h4>
            <Steps>
              <li>Trong cùng hộp thoại bấm <K>Generate Drill Files…</K></li>
              <li>Định dạng <b>Excellon</b>, đơn vị <b>mm</b>, <b>tách PTH và NPTH thành file riêng</b>, gốc toạ độ <b>Absolute</b> (trùng gốc với Gerber).</li>
              <li>Bấm <K>Generate Drill File</K>, nén toàn bộ thư mục <K>fab/</K> (<K>.gbr/.gtl/.gbl/…</K>, <K>.drl</K>, <K>.gbrjob</K>) thành file zip rồi tải lên.</li>
            </Steps>
          </div>
          <div>
            <h4 className="mb-1 font-semibold">4. BOM (CSV)</h4>
            <Steps>
              <li>Schematic Editor → <K>Tools → Generate Bill of Materials…</K> (KiCad 8 trở lên).</li>
              <li>Các trường: <K>Reference</K>, <K>Value</K>, <K>Footprint</K>, <K>Qty</K>, thêm <K>MPN</K> / <K>LCSC</K> và <K>DNP</K> nếu có.</li>
              <li>Nhóm theo Value + Footprint, dùng preset <b>CSV</b> với dấu phân cách là dấu phẩy, rồi bấm <K>Export</K>.</li>
            </Steps>
            <p className="mt-1">Tên cột designator được chấp nhận: <K>Reference</K>, <K>Refs</K>, <K>Designator</K>, <K>Ref</K>…; dạng khoảng <K>R1-R4</K> và danh sách <K>C3,C10</K> đều đọc được. BOM theo mẫu JLCPCB dùng được trực tiếp.</p>
          </div>
          <div>
            <h4 className="mb-1 font-semibold">Dòng lệnh (CI)</h4>
            <Code>{cliExport}</Code>
          </div>
        </div>
      ),
    },
    {
      id: 'other-eda',
      title: 'Altium Designer, EasyEDA và chế độ chỉ kiểm tra gia công',
      body: (
        <div className="space-y-3">
          <p>Ô PCB nhận cả board từ phần mềm khác. Server chuyển sang KiCad bằng <K>kicad-cli pcb import</K> (KiCad 10), giữ lại file gốc, rồi chạy phân tích đầy đủ. Tính năng này cần image Docker <K>kicad</K>, bản slim chỉ nhận file KiCad.</p>
          <ul className="list-disc space-y-1 pl-5">
            <li><b>Altium Designer</b>: tải file <K>.PcbDoc</K> (định dạng nhị phân). BOM: <K>Reports → Bill of Materials</K>, xuất dạng <b>CSV</b> (cột <K>Comment</K> được đọc là giá trị, <K>Manufacturer Part Number 1</K> là MPN). Gerber: <K>File → Fabrication Outputs → Gerber Files</K> và <K>NC Drill Files</K>; file khoan <K>.TXT</K>, viền <K>.GKO</K>/<K>.GM1</K>, đơn vị inch/mm đều đọc được.</li>
            <li><b>EasyEDA Std</b>: <K>Document → Export → EasyEDA Source</K> (file PCB <K>.json</K> hoặc file zip). <b>EasyEDA Pro</b>: <K>File → Save As</K> / xuất dự án dạng <K>.epro</K>. BOM: <K>Export → BOM</K>, file UTF-16 phân cách bằng tab với các cột <K>Name</K>/<K>Manufacturer Part</K>/<K>Supplier Part</K> đọc được trực tiếp. Gerber: <K>Fabrication → PCB Fabrication File (Gerber)</K>, tải lên file zip.</li>
            <li>Sau khi nhập, hãy đối chiếu hình board với thiết kế gốc. Vùng đổ đồng, vùng cấm và pad hình dạng tuỳ chỉnh là những chỗ hay bị khác. Footprint từ các phần mềm này không có model 3D của KiCad nên hiển thị dạng khối. Cảnh báo của bộ nhập được liệt kê trong mục phát hiện.</li>
          </ul>
          <p><b>Chỉ kiểm tra gia công</b>: để trống ô PCB, chỉ tải file zip Gerber/khoan và/hoặc BOM. Kết quả gồm phần kiểm tra gia công (thiếu hoặc trùng lớp, đường viền, giới hạn khoan và track, luật thiết kế, lỗ mạ/không mạ) và phần kiểm tra BOM. Mô phỏng nguồn và nhiệt cần có file PCB.</p>
        </div>
      ),
    },
    {
      id: 'scenario',
      title: 'Mô tả kịch bản vận hành',
      body: (
        <div className="space-y-2">
          <ul className="list-disc space-y-1 pl-5">
            <li><b>Rail</b>: net, điện áp và <b>nguồn</b> là chỗ dòng điện đi vào (một linh kiện <K>J1</K> hoặc một chân <K>J1.2</K>). <K>maxDropPct</K> là mức sụt áp cho phép, <K>maxCurrentA</K> là dòng nguồn cấp được.</li>
            <li><b>Tải</b>: linh kiện, net lấy dòng, net trả về và dòng điện. Với MOSFET phía thấp đóng cắt motor thì để trống net cấp, chỉ nhập net trả về.</li>
            <li><b>Bộ ổn áp</b>: <K>linear</K> toả nhiệt (Vin−Vout)·I; <K>switching</K> toả nhiệt Pout·(1/η−1); <K>switch</K> (load switch/MOSFET) toả nhiệt I²·Ron.</li>
            <li><b>Linh kiện</b>: công suất, θJB và nhiệt độ tối đa lấy từ datasheet. Các giá trị này chính xác hơn giá trị mặc định.</li>
            <li>Với motor/servo: nhập <b>dòng trung bình khi chạy có tải</b> để đánh giá nhiệt, và <b>dòng kẹt (stall)</b> để xét trường hợp xấu nhất cho track và sụt áp.</li>
          </ul>
          <p>Kịch bản tương tự cũng truyền được cho CLI dưới dạng JSON:</p>
          <Code>{scenarioJSON}</Code>
        </div>
      ),
    },
    {
      id: 'read',
      title: 'Đọc kết quả',
      body: (
        <ul className="list-disc space-y-1 pl-5">
          <li><b>Đạt</b>: không có lỗi hay cảnh báo. <b>Cần xem</b>: chỉ có cảnh báo. <b>Không đạt</b>: có ít nhất một lỗi. Mỗi lỗi trừ 15 điểm, mỗi cảnh báo trừ 4, mỗi thông tin trừ 1.</li>
          <li><b>Điểm nghẽn dòng</b>: dây dẫn vượt ~35 A/mm² hoặc vượt dòng cho phép để tăng 10 °C theo IPC-2221 sẽ nóng và gây sụt áp. Cách xử lý: nới rộng track, thêm vùng đồng hoặc via song song.</li>
          <li><b>3D</b>: chế độ <P>Thực tế</P> dùng model STEP thật từ thư viện KiCad. Chế độ <P>Nhiệt độ</P> phủ bản đồ nhiệt và tô màu linh kiện theo nhiệt độ junction. Linh kiện không có model trong thư viện được vẽ dạng khối.</li>
          <li>Kết quả nhiệt là ước lượng bậc một (±20–30 %). Nên dùng để xếp hạng rủi ro và so sánh các phiên bản, rồi kiểm chứng lại bằng camera nhiệt hoặc cặp nhiệt.</li>
        </ul>
      ),
    },
    {
      id: 'cli',
      title: 'Dòng lệnh và CI',
      body: (
        <Code>{`docker run --rm -v "$PWD:/w" -w /w probatio probatio \\
  -pcb board.kicad_pcb -bom fab/bom.csv -gerber gerbers.zip -scenario scenario.json
# mã thoát: 0 đạt · 1 cần xem · 2 không đạt · 3 lỗi đầu vào`}</Code>
      ),
    },
  ]
}

export default function GuidePage() {
  const { lang, t } = useI18n()
  const sections = lang === 'vi' ? sectionsVi() : sectionsEn()
  return (
    <div className="grid gap-6 lg:grid-cols-[220px_1fr]">
      <aside className="lg:sticky lg:top-4 lg:self-start">
        <h1 className="mb-2 font-serif text-xl tracking-wide">{t('guide.title')}</h1>
        <nav className="space-y-1 text-sm">
          {sections.map((s) => (
            <a key={s.id} href={`#${s.id}`} className="block rounded px-2 py-1 text-slate-600 hover:bg-slate-100 hover:text-slate-900">{s.title}</a>
          ))}
        </nav>
        <Link to="/" className="mt-4 block text-sm text-indigo-600 hover:underline">{t('guide.start')}</Link>
      </aside>
      <div className="space-y-5 text-sm leading-relaxed text-slate-700">
        {sections.map((s) => (
          <Card key={s.id} title={<span id={s.id} className="scroll-mt-4">{s.title}</span>}>
            <div className="space-y-2">{s.body}</div>
          </Card>
        ))}
      </div>
    </div>
  )
}
